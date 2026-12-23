package acpagent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/invokr-agent/acp"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/clients"
)

var modes = []acp.SessionMode{
	{ID: acp.SessionModeID(approval.Manual), Name: "Manual", Description: "ask before tools that need approval"},
	{ID: acp.SessionModeID(approval.Auto), Name: "Auto", Description: "run workspace tools without asking"},
	{ID: acp.SessionModeID(approval.Plan), Name: "Plan", Description: "read and plan; no changes"},
}

var modeCommand = acp.AvailableCommand{Name: "mode", Description: "show or set approval mode",
	Input: &acp.AvailableCommandInput{Hint: "[manual|auto|plan]"}}

var reasoningLevels = []string{"default", "none", "minimal", "low", "medium", "high", "xhigh", "max"}

const (
	configModel     acp.SessionConfigID = "model"
	configReasoning acp.SessionConfigID = "reasoning"
	configMode      acp.SessionConfigID = "mode"
	listModelsWait                      = 3 * time.Second
)

type modelSession interface {
	SetModel(string)
	Model() string
	PendingModel() string
}

// selectedModel is what the client picked, before the next turn applies it.
func selectedModel(ms modelSession) string { return cmp.Or(ms.PendingModel(), ms.Model()) }

type modelLister interface {
	ListModels(context.Context) ([]string, error)
}

type reasoningSession interface {
	SetReasoningEffort(string) error
	ReasoningEffort() clients.ReasoningState
}

func modeState(p *approval.Policy) *acp.SessionModeState {
	return &acp.SessionModeState{CurrentModeID: acp.SessionModeID(p.Mode()), AvailableModes: modes}
}

func (a *Agent) SetSessionMode(ctx context.Context, req acp.SetSessionModeRequest) (acp.SetSessionModeResponse, error) {
	sess, err := a.session(req.SessionID)
	if err != nil {
		return acp.SetSessionModeResponse{}, err
	}
	if err := a.setMode(ctx, req.SessionID, sess, string(req.ModeID)); err != nil {
		return acp.SetSessionModeResponse{}, acp.NewError(acp.ErrInvalidParams, err.Error())
	}
	return acp.SetSessionModeResponse{}, nil
}

// The human at the terminal owns the host's approval mode. A chat contact on
// a shared session may only narrow it to Plan: it stops the host from changing
// anything, so it cannot widen or redirect what the human will run.
func (a *Agent) setMode(ctx context.Context, id acp.SessionID, sess *chatSession, mode string) error {
	if a.bound != nil && approval.Mode(mode) != approval.Plan {
		return fmt.Errorf("acp: a shared session cannot change the host's mode to %s; only plan", mode)
	}
	if err := sess.approvals.Policy.SetMode(approval.Mode(mode)); err != nil {
		return err
	}
	if err := a.update(ctx, id, acp.SessionUpdate{CurrentModeUpdate: &acp.CurrentModeUpdate{CurrentModeID: acp.SessionModeID(mode)}}); err != nil {
		return err
	}
	return a.update(ctx, id, acp.SessionUpdate{ConfigOptionUpdate: &acp.ConfigOptionUpdate{ConfigOptions: configOptions(sess)}})
}

func (a *Agent) modeText(ctx context.Context, id acp.SessionID, sess *chatSession, input string) (string, bool) {
	fields := strings.Fields(input)
	if len(fields) == 0 || (fields[0] != "/mode" && fields[0] != "/approvals") {
		return "", false
	}
	switch len(fields) {
	case 1:
		return "mode: " + string(sess.approvals.Policy.Mode()), true
	case 2:
		if err := a.setMode(ctx, id, sess, fields[1]); err != nil {
			return err.Error(), true
		}
		return "mode: " + fields[1] + " (future calls; running work keeps its permissions)", true
	}
	return "usage: /mode [manual|auto|plan]", true
}

func (a *Agent) SetSessionConfigOption(ctx context.Context, req acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	sess, err := a.session(req.SessionID)
	if err != nil {
		return acp.SetSessionConfigOptionResponse{}, err
	}
	var value string
	if err := json.Unmarshal(req.Value, &value); err != nil {
		return acp.SetSessionConfigOptionResponse{}, acp.NewError(acp.ErrInvalidParams, "acp: config value must be a string")
	}
	ms, canModel := sess.IdentifiedSession.(modelSession)
	rs, canReason := sess.IdentifiedSession.(reasoningSession)
	switch {
	case req.ConfigID == configModel && canModel:
		if value != selectedModel(ms) && !slices.Contains(sess.listed(), value) {
			return acp.SetSessionConfigOptionResponse{}, acp.NewError(acp.ErrInvalidParams, fmt.Sprintf("acp: model %q is not offered", value))
		}
		ms.SetModel(value)
	case req.ConfigID == configReasoning && canReason:
		err = rs.SetReasoningEffort(value)
	case req.ConfigID == configMode:
		err = a.setMode(ctx, req.SessionID, sess, value)
	default:
		err = fmt.Errorf("acp: unknown config option %q", req.ConfigID)
	}
	if err != nil {
		return acp.SetSessionConfigOptionResponse{}, acp.NewError(acp.ErrInvalidParams, err.Error())
	}
	return acp.SetSessionConfigOptionResponse{ConfigOptions: configOptions(sess)}, nil
}

// Once per session: option updates must not wait on the model server.
func listModels(ctx context.Context, sess *chatSession) {
	ms, ok := sess.IdentifiedSession.(modelSession)
	if !ok {
		return
	}
	models := []string{ms.Model()}
	if lister, ok := sess.IdentifiedSession.(modelLister); ok {
		listCtx, cancel := context.WithTimeout(ctx, listModelsWait)
		defer cancel()
		if listed, err := lister.ListModels(listCtx); err == nil && len(listed) > 0 {
			models = listed
		}
	}
	sess.modelsMu.Lock()
	sess.models = models
	sess.modelsMu.Unlock()
}

func configOptions(sess *chatSession) []acp.SessionConfigOption {
	var out []acp.SessionConfigOption
	if ms, ok := sess.IdentifiedSession.(modelSession); ok {
		current, models := selectedModel(ms), sess.listed()
		if !slices.Contains(models, current) {
			models = append(slices.Clone(models), current) // switched by /model or /profile
		}
		out = append(out, selectConfig(configModel, "Model", acp.SessionConfigOptionCategoryModel, current, plainOptions(models)))
	}
	if rs, ok := sess.IdentifiedSession.(reasoningSession); ok {
		level := cmp.Or(rs.ReasoningEffort().Level, "default")
		out = append(out, selectConfig(configReasoning, "Reasoning", acp.SessionConfigOptionCategoryThoughtLevel, level, plainOptions(reasoningLevels)))
	}
	return append(out, modeConfig(string(sess.approvals.Policy.Mode())))
}

// modeConfig repeats modeState as an option: a client that reads config options
// ignores modes.
func modeConfig(current string) acp.SessionConfigOption {
	var options []acp.SessionConfigSelectOption
	listed := false
	for _, m := range modes {
		listed = listed || string(m.ID) == current
		options = append(options, acp.SessionConfigSelectOption{Value: acp.SessionConfigValueID(m.ID), Name: m.Name, Description: m.Description})
	}
	if !listed { // the host may run in yolo, which no client can pick
		options = append(options, plainOptions([]string{current})...)
	}
	return selectConfig(configMode, "Mode", acp.SessionConfigOptionCategoryMode, current, options)
}

func plainOptions(values []string) []acp.SessionConfigSelectOption {
	options := make([]acp.SessionConfigSelectOption, len(values))
	for i, v := range values {
		options[i] = acp.SessionConfigSelectOption{Value: acp.SessionConfigValueID(v), Name: v}
	}
	return options
}

func selectConfig(id acp.SessionConfigID, name string, category acp.SessionConfigOptionCategory, current string, options []acp.SessionConfigSelectOption) acp.SessionConfigOption {
	currentJSON, _ := json.Marshal(current)
	optionsJSON, _ := json.Marshal(options)
	return acp.SessionConfigOption{ID: id, Name: name, Category: category, Type: "select", CurrentValue: currentJSON, Options: optionsJSON}
}
