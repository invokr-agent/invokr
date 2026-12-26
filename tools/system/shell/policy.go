package shell

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/invokr-agent/invokr/support/fsutil"
	"github.com/invokr-agent/invokr/support/strutil"
	"github.com/invokr-agent/invokr/tools/system/workspace"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// The model writes a bash line and bash runs it (exec.go). Nothing here
// executes anything: the line is parsed into an AST once and walked to answer
// two questions before the sandbox ever sees it — is every command root on the
// allowlist, and which approval tier does the whole line need. The allowlist
// is the outer gate: a root that is not allowed (and not a routed interpreter
// or workspace script) refuses the line, exactly as the argv-only tool did.
// The walk is an allowlist over AST node types: inertNodes and the cases in
// visit are the only constructs the policy understands. Any other node type —
// an arithmetic command, a coprocess, a brace expansion, a [[ ]] test — refuses
// the line rather than passing through unrecognised, so supporting a new
// construct is an explicit edit here. Constructs the walk understands but
// cannot classify statically (a substitution, a background job) fail closed to
// the write tier, so the human sees them before they run.

// policy is what the walk decides about one line.
type policy struct {
	publishes bool
	tier      shellTier
	// reasons name what forced the tier, for the approval card and the audit.
	reasons []string
	// causes are the parts of the line behind the reasons, highest tier first.
	causes []string
	// roots are the command names the line runs, in order, deduplicated.
	roots []string
	// sandboxExec marks a root that is not allowlisted but routed into the
	// sandbox as project code (an interpreter or a workspace script).
	sandboxExec bool
	// scripts are the literal file paths those roots run, shown to the approver.
	scripts []string
	// written are the literal paths the line redirects output to.
	written []string
}

// harmlessBuiltins run inside bash without reaching the allowlist: they touch
// no file and start no program.
var harmlessBuiltins = []string{"cd", "true", "false", "test", "[", "[[", "printf", "exit", "return", "break", "continue", ":", "unset", "shift", "read", "set", "wait", "type", "getopts", "times", "help"}

// opaqueBuiltins hide the command they run from the walk, so the line is
// refused rather than classified. The declaration builtins are here because
// one that reaches a call was quoted or escaped (`\export PATH=x`): the parser
// made no DeclClause of it, so the assignment gate never saw its names.
var opaqueBuiltins = []string{"eval", "exec", "source", ".", "command", "builtin", "enable", "trap", "hash", "local", "export", "declare", "readonly", "typeset", "let"}

// classifyLine parses command and walks it. baseDir is the directory the call
// runs in, used to resolve a workspace script; wsp resolves script paths. With
// allowAny set, a root that is not allowlisted is demoted to the write tier
// instead of refused, so the approver (not the allowlist) decides.
func classifyLine(command string, allowed map[string]struct{}, allowedList []string, wsp workspace.Policy, baseDir string, allowAny bool) (policy, error) {
	// bash joins the lines first, so `$\<newline>(cmd)` runs cmd; the parser
	// reads it as text.
	if strings.Contains(command, "$\\\n") {
		return policy{}, fmt.Errorf("command %q is not allowed: a line continuation splits a $ expansion; write it on one line", shellCommandLabel(command))
	}
	file, err := syntax.NewParser(syntax.KeepComments(false), syntax.Variant(syntax.LangBash)).
		Parse(strings.NewReader(command), "")
	if err != nil {
		return policy{}, fmt.Errorf("command %q is not valid bash (%v); fix the syntax and resend", shellCommandLabel(command), err)
	}
	refused, brace := braceExpansion(file, wsp)
	if refused != "" {
		return policy{}, fmt.Errorf("command %q is not allowed: %q is a brace expansion, which the policy cannot resolve to the paths it names; write them out", shellCommandLabel(command), refused)
	}
	w := policyWalker{line: command, allowed: allowed, allowedList: allowedList, allowAny: allowAny, wsp: wsp, baseDir: baseDir, pol: policy{tier: shellTierReadonly}}
	if err := w.walk(file); err != nil {
		return policy{}, err
	}
	if brace != "" {
		w.demote(braceTier(w.pol.roots), "expands a brace list")
		w.addCause(brace)
	}
	if len(w.pol.roots) == 0 && !w.sawBuiltin {
		return policy{}, fmt.Errorf("command %q runs nothing", shellCommandLabel(command))
	}
	return w.pol, nil
}

type policyWalker struct {
	line        string
	allowed     map[string]struct{}
	allowedList []string
	// allowAny lifts the allowlist gate: see classifyLine.
	allowAny bool
	wsp      workspace.Policy
	baseDir  string
	pol      policy
	// prefixAssigns are the build-tool variables set as a prefix on an allowed
	// command in this line (see allowBuildPrefixes).
	prefixAssigns []*syntax.Assign
	// sawBuiltin records a harmless builtin as the line's only command
	// (`printf`, `test -f x`, `true`): the line runs something, so it must
	// not be refused as empty.
	sawBuiltin bool
	// ranks orders pol.reasons, see addReason.
	ranks []int
	// raised is the highest rank a reason of the current node had, 0 for none;
	// causeRanks orders pol.causes.
	raised     int
	causeRanks []int
	// stdinArgs marks the command xargs runs: stdin adds arguments to it.
	// xargsFlags is the text of the options before that command.
	stdinArgs  bool
	xargsFlags string
}

func (w *policyWalker) addRoot(root string) {
	if !slices.Contains(w.pol.roots, root) {
		w.pol.roots = append(w.pol.roots, root)
	}
}

// demote raises the line to tier for what a command does.
func (w *policyWalker) demote(tier shellTier, reason string) {
	w.addReason(tier, 2*tierRank(tier)+1, reason)
}

// addReason raises the tier and lists the reason by rank, highest first: the
// card may cut the list, and must show what matters most.
func (w *policyWalker) addReason(tier shellTier, rank int, reason string) {
	w.pol.tier, w.raised = maxTier(w.pol.tier, tier), max(w.raised, rank)
	if slices.Contains(w.pol.reasons, reason) {
		return
	}
	at := slices.IndexFunc(w.ranks, func(other int) bool { return other < rank })
	if at < 0 {
		at = len(w.ranks)
	}
	w.ranks = slices.Insert(w.ranks, at, rank)
	w.pol.reasons = slices.Insert(w.pol.reasons, at, reason)
}

// addCause records the part of the line behind the reasons just added. A part
// of a listed one is not repeated.
func (w *policyWalker) addCause(part string) {
	at := len(w.causeRanks)
	for i, rank := range w.causeRanks {
		if rank >= w.raised && strings.Contains(w.pol.causes[i], part) {
			return
		}
		if rank < w.raised {
			at = min(at, i)
		}
	}
	w.causeRanks = slices.Insert(w.causeRanks, at, w.raised)
	w.pol.causes = slices.Insert(w.pol.causes, at, part)
}

// ask demotes the line to the write tier and tells the approver which part of
// it the policy cannot judge, why, and how to write it instead.
// It ranks below what a command does.
func (w *policyWalker) ask(part, why string) {
	w.addReason(shellTierWrite, 2*tierRank(shellTierWrite), quotePart(part)+": "+why)
}

// quotePart quotes model-written text for a reason or a refusal, escaping what
// could pass for the card's own text. A cut is marked.
func quotePart(part string) string {
	const limit = 120
	if runes := []rune(part); len(runes) > limit {
		part = string(runes[:limit]) + "…"
	}
	return strconv.Quote(part)
}

// source returns the text of a node as the line spells it.
func (w *policyWalker) source(n syntax.Node) string {
	from, to := n.Pos().Offset(), n.End().Offset()
	if from > to || to > uint(len(w.line)) {
		return w.line
	}
	return w.line[from:to]
}

// braceTier is the tier an admitted brace expansion forces. A root whose tier
// depends on its subcommand reads the unexpanded `{fetch,}` as an unknown
// subcommand, which classifies as write — so `git {fetch,} origin` would run
// unprompted wherever writes are allowed and the network is not. Any such root
// on the line lifts the whole line to the network tier; a brace over plain
// paths (`mkdir -p c/{d,e}`) stays at write.
func braceTier(roots []string) shellTier {
	for _, root := range roots {
		if rule := commandRules[root]; len(rule.Network) > 0 || rule.AlwaysNetwork {
			return shellTierNetwork
		}
	}
	return shellTierWrite
}

// tierRanks orders the tiers; an unlisted tier ranks 0 (read-only).
var tierRanks = map[shellTier]int{shellTierNetwork: 2, shellTierWrite: 1}

func tierRank(t shellTier) int { return tierRanks[t] }

// walk visits every node once and refuses any node type the policy does not
// explicitly understand.
func (w *policyWalker) walk(file *syntax.File) error {
	var walkErr error
	syntax.Walk(file, func(n syntax.Node) bool {
		if walkErr != nil || n == nil {
			return false
		}
		w.raised = 0
		if walkErr = w.visit(n); w.raised > 0 {
			w.addCause(w.source(n))
		}
		return walkErr == nil
	})
	return walkErr
}

// visit classifies one node. Every node type the policy understands has a case
// here or in inertNodes; anything else refuses the line.
func (w *policyWalker) visit(n syntax.Node) error {
	switch x := n.(type) {
	case *syntax.CallExpr:
		w.pol.publishes = w.pol.publishes || publishesCall(x)
		return w.call(x)
	case *syntax.DeclClause:
		return w.declClause(x)
	case *syntax.Assign:
		return w.assign(x)
	case *syntax.ParamExp:
		return w.paramExp(x)
	case *syntax.Redirect:
		w.redirect(x)
		if x.N != nil && strings.HasPrefix(x.N.Value, "{") { // {NAME}> sets NAME
			return w.checkName(strings.Trim(x.N.Value, "{}"))
		}
	case *syntax.WordIter:
		// `for NAME in ...` and `select NAME in ...` set NAME on every
		// iteration. The name is a bare Lit, never an Assign, so it reaches
		// no other gate.
		return w.assignsVariable(x.Name.Value)
	default:
		if !w.demoteNode(n) && !inertNode(n) {
			return w.refuseNode(n)
		}
	}
	return nil
}

// redirectName matches a {NAME[...]} word, which a redirect after it can use
// as a variable. The parser reports one with an expansion as a plain word.
var redirectName = regexp.MustCompile(`(?s)^\{\w+\[.*\]\}$`)

// demoteNode handles the node types the walk understands but cannot classify
// statically: they pass, at the write tier, so a human sees them. It reports
// whether the node was one of them.
func (w *policyWalker) demoteNode(n syntax.Node) bool {
	switch x := n.(type) {
	case *syntax.SglQuoted:
		if x.Dollar {
			w.ask(w.source(x), "uses a $'...' escape, which bash decodes only while running; write the characters themselves, or approve")
		}
	case *syntax.DblQuoted:
		if x.Dollar {
			w.ask(w.source(x), `uses a $"..." translation, whose text invokr can't see; use plain quotes, or approve`)
		}
	case *syntax.Word:
		if redirectName.MatchString(w.source(x)) {
			w.ask(w.source(x), uncheckedReason)
		}
	case *syntax.CmdSubst:
		w.ask(w.source(x), "runs a command substitution, whose output invokr can't know beforehand; run it as its own command first, or approve")
	case *syntax.ProcSubst:
		w.ask(w.source(x), "runs a process substitution, whose output invokr can't know beforehand; use a pipe, or approve")
	case *syntax.Stmt:
		if x.Background || x.Coprocess {
			w.ask(w.source(x), "starts a background job, which can go on after the line is done; drop the &, or approve")
		}
	default:
		return false
	}
	return true
}

// inertNode reports whether a node type carries no policy meaning of its own:
// grouping and control flow whose parts are walked anyway, and the literal
// pieces of a word. Adding a type here admits every line that can contain it.
func inertNode(n syntax.Node) bool {
	switch n.(type) {
	case *syntax.File, *syntax.Lit, *syntax.DblQuoted, *syntax.Comment,
		*syntax.BinaryCmd, *syntax.Subshell, *syntax.Block,
		*syntax.IfClause, *syntax.ForClause, *syntax.WhileClause,
		*syntax.CaseClause, *syntax.CaseItem:
		return true
	}
	return false
}

// refusal says what a refused node is and what to write instead.
func refusal(n syntax.Node) string {
	switch n.(type) {
	case *syntax.ArithmExp, *syntax.ArithmCmd, *syntax.LetClause, *syntax.UnaryArithm, *syntax.BinaryArithm:
		return "is arithmetic, which bash works out only while running; write the result as a fixed number"
	case *syntax.TestClause:
		return "is a [[ ]] test, which can evaluate its operands; use [ ] with quoted values"
	case *syntax.FuncDecl:
		return "defines a function, which can replace a command; write its commands in the line"
	case *syntax.ArrayExpr:
		return "is an array list, which invokr does not follow; use plain variables or a for loop"
	case *syntax.ExtGlob:
		return "is an extended pattern, whose matches invokr can't know; use * and ?, or name the files"
	case *syntax.CoprocClause:
		return "starts a coprocess, whose input and output invokr can't follow; use a pipe"
	case *syntax.TimeClause:
		return "times a command; run the command without time"
	}
	return "is a shell construct invokr does not know; rewrite it as plain commands"
}

func (w *policyWalker) refuseNode(n syntax.Node) error {
	return fmt.Errorf("command %q is not allowed: %s %s", shellCommandLabel(w.line), quotePart(w.source(n)), refusal(n))
}

// braceExpansion inspects the brace expansions in a line. It reports the first
// word the policy cannot admit, and an admissible one if there is any (the
// line is then demoted, so the approver sees it).
//
// A brace expansion naming workspace paths is the ordinary way to make a tree
// (`mkdir -p a b c/{d,e}`), and refusing it cost a turn on greenfield work
// (r10 W1/1). One whose alternatives can leave the workspace
// (`cat {/etc/,}passwd`) is still refused: the policy cannot resolve what
// those name. A `..` anywhere is refused with them, which also refuses ranges
// (`a{1..3}`) — a range is rare enough not to be worth telling apart from a
// path escape. A brace in command position needs no case of its own: the
// unexpanded word is not on the allowlist, so the line is refused there.
//
// The default parser reports `{/etc/,}passwd` as a single Lit, so without this
// the word reads as a literal workspace-relative path. SplitBraces runs on a
// copy of the word: syntax.Walk has no case for the BraceExp nodes it would
// introduce. It alone decides what expands: it follows bash, so a bare `{}`
// (find -exec cat {} +) stays a literal while `{/etc/passwd,\{}` is a list.
// Heredoc bodies are skipped: bash never brace-expands them, and
// the model's `cat > f.py <<'EOF'` scripts are full of dict literals and
// f-strings that would otherwise be refused as path expansions (round-6 bench,
// 21 of 31 shell failures).
func braceExpansion(file *syntax.File, wsp workspace.Policy) (refused, admitted string) {
	scan := braceScan{wsp: wsp}
	syntax.Walk(file, scan.visit)
	return scan.refused, scan.admitted
}

// braceScan carries the state of one braceExpansion walk: the first word the
// policy refuses, and an admissible one.
type braceScan struct {
	refused  string
	admitted string
	wsp      workspace.Policy
}

func (s *braceScan) visit(n syntax.Node) bool {
	switch x := n.(type) {
	case *syntax.Redirect:
		return x.Hdoc == nil
	case *syntax.Word:
		s.word(x)
	}
	return s.refused == ""
}

// maxBraceExpansions caps the enumeration: a word producing more paths than
// this is not something the policy should be reasoning about literally.
const maxBraceExpansions = 64

// word admits one brace expansion when every path it enumerates is one the
// policy would have admitted written out. The model writes both shapes —
// `c/{d,e}` and the workspace's own absolute path with a brace on the end
// (r11 W1/1) — and the second is no more dangerous than the first. Nested
// braces enumerate like any other.
func (s *braceScan) word(word *syntax.Word) {
	src := wordSource(word)
	clone, splits := splitBraces(word)
	if !splits {
		return
	}
	if strings.Contains(src, "..") {
		s.refused = src
		return
	}
	seen := 0
	for expanded, err := range expand.BracesSeq(nil, clone) {
		seen++
		if err != nil || seen > maxBraceExpansions || len(expanded.Parts) > 0 && !s.insideWorkspace(expanded) {
			s.refused = src
			return
		}
	}
	if seen > 0 {
		s.admitted = src
	}
}

// splitBraces splits a copy of word, and reports whether bash expands it.
func splitBraces(word *syntax.Word) (*syntax.Word, bool) {
	clone := &syntax.Word{Parts: slices.Clone(word.Parts)}
	return clone, syntax.SplitBraces(clone)
}

// insideWorkspace reports whether one enumerated path stays in the workspace:
// a relative path does unless ~ or .. leads out, an absolute one only under the
// root.
func (s *braceScan) insideWorkspace(word *syntax.Word) bool {
	path, literal := literalWord(word)
	if !literal {
		path = wordSource(word)
	}
	if !filepath.IsAbs(path) {
		return !argEscapesWorkspace(path) // bash expands ~ after the braces
	}
	_, inside := fsutil.RelInside(s.wsp.Root, filepath.Clean(path))
	return s.wsp.Root != "" && inside
}

// call classifies one command by its root. The root must be a literal word:
// a variable in command position cannot be checked against the allowlist.
func (w *policyWalker) call(c *syntax.CallExpr) error {
	if len(c.Args) == 0 {
		return nil // a bare assignment
	}
	root, ok := literalWord(c.Args[0])
	if !ok {
		return fmt.Errorf("command %q is not allowed: the command name %q is a variable and cannot be checked against the allowlist; call the program by its literal path (e.g. ./bin/tool list, not $BIN list) and keep variables out of the command position", shellCommandLabel(w.line), wordSource(c.Args[0]))
	}
	if handled, err := w.wrapper(root, c); handled {
		return err
	}
	args, argsLiteral := argWords(c.Args[1:])
	if builtin, err := w.builtin(root, c.Args[1:], args, argsLiteral); builtin || err != nil {
		return err
	}
	w.addRoot(root)
	// Prefixes are recorded before the allowlist gate: an interpreter routed
	// into the sandbox is not on the allowlist, and `PYTHONPATH=. python3 x.py`
	// is how the model runs a script that imports the workspace.
	w.allowBuildPrefixes(c)
	if _, allowed := w.allowed[root]; !allowed || slices.Contains(sandboxInterpreters, root) {
		return w.route(root, scriptOf(root, args, argsLiteral))
	}
	tier := maxTier(classifyShellCommand(root, args), w.unseenArgsTier(root, args, argsLiteral))
	if tier != shellTierReadonly {
		w.demote(tier, fmt.Sprintf("%s is %s", root, tierWord(tier)))
	}
	return nil
}

// unseenArgsTier is the tier a rule that reads arguments needs when some are
// not in the line: held in an expansion, or added by xargs.
func (w *policyWalker) unseenArgsTier(root string, args []string, argsLiteral bool) shellTier {
	if argsLiteral && !w.stdinArgs || !ruleInspectsFlags(root) {
		return shellTierReadonly
	}
	if !w.stdinArgs {
		return shellTierWrite
	}
	w.ask(root, "xargs adds arguments to it from its input, so invokr can't see which options it gets; name the files in the command, or approve")
	if sub, _, done := classifySubcommand(root, args); !done && plainWord.MatchString(sub) && !replaceFlag.MatchString(w.xargsFlags) {
		return shellTierWrite
	}
	return braceTier([]string{root}) // the input can name the subcommand
}

// replaceFlag matches the xargs options that put its input inside the words of
// the command.
var replaceFlag = regexp.MustCompile(`(^| )(-[0rtx]*[Ii]|--replace)`)

var plainWord = regexp.MustCompile(`^[a-z-]+$`)

// wrapperRule describes a root that runs no program of its own. flags match
// its flags that are complete in one word (xargs -i and -l take only an
// attached value), valueFlags those that consume the next word; any other
// spelling is refused.
// operand matches the word that belongs to the wrapper itself (timeout's
// duration); a wrapper with one also needs a command, while xargs alone runs
// echo.
type wrapperRule struct {
	flags, valueFlags, operand *regexp.Regexp
}

// wrapperRules classifies `timeout [flags] <duration> <cmd> ...` and
// `xargs [flags] [cmd ...]` by the command they wrap: neither reads nor
// writes, so tiering them read-only would launder `xargs rm` past the
// allowlist. The wrapper's own flags are skipped, then the rest is classified
// as if it had been called directly.
var wrapperRules = map[string]wrapperRule{
	"timeout": {
		flags:      regexp.MustCompile(`^(--|-[fpv]+|-[ks].+|--(foreground|preserve-status|verbose)|--(signal|kill-after)=.+)$`),
		valueFlags: regexp.MustCompile(`^(-[ks]|--signal|--kill-after)$`),
		operand:    regexp.MustCompile(`^[0-9]*\.?[0-9]+[smhd]?$`),
	},
	"xargs": {
		flags:      regexp.MustCompile(`(?s)^(--|-[0rtx]+|-[il]|-[0rtx]*[adEIiLlnPs].+|--(null|no-run-if-empty|verbose|exit|help|version|replace|max-lines|eof)|--(arg-file|delimiter|replace|max-lines|eof|max-args|max-procs|max-chars)=.*)$`),
		valueFlags: regexp.MustCompile(`^(-[adEILnPs]|--arg-file|--delimiter|--max-args|--max-procs|--max-chars)$`),
	},
}

// wrapper handles the roots that run no program of their own: the line is
// classified by the command they wrap, so an allowlisted wrapper cannot
// launder a refused or write-tier target. It reports whether root was one.
func (w *policyWalker) wrapper(root string, c *syntax.CallExpr) (bool, error) {
	rule, isWrapper := wrapperRules[root]
	if _, allowed := w.allowed[root]; !allowed || !isWrapper {
		return false, nil
	}
	w.addRoot(root)
	if w.stdinArgs {
		return true, fmt.Errorf("command %q is not allowed: xargs runs %s, so invokr can't tell which command runs; call %s first, or name the arguments in the command", shellCommandLabel(w.line), root, root)
	}
	rest, err := w.skipWrapperFlags(root, c.Args[1:], rule)
	if err != nil {
		return true, err
	}
	if len(rest) == 0 {
		if rule.operand != nil {
			return true, fmt.Errorf("command %q is not allowed: %s wraps no command", shellCommandLabel(w.line), root)
		}
		return true, nil
	}
	flags, _ := argWords(c.Args[1 : len(c.Args)-len(rest)])
	w.stdinArgs, w.xargsFlags = root == "xargs", strings.Join(flags, " ")
	defer func() { w.stdinArgs = false }()
	return true, w.call(&syntax.CallExpr{Args: rest})
}

// skipWrapperFlags drops a wrapper's leading flags, their values and its
// operand, and returns what is left: the wrapped command. Every word it skips
// must be one literal word. A flag's value may also be quoted.
func (w *policyWalker) skipWrapperFlags(wrapper string, rest []*syntax.Word, rule wrapperRule) ([]*syntax.Word, error) {
	for len(rest) > 0 {
		word, ok := literalWord(rest[0])
		if ok && !strings.HasPrefix(word, "-") {
			break
		}
		takesValue := rule.valueFlags.MatchString(word)
		if !oneWord(rest[0], ok) || !takesValue && !rule.flags.MatchString(word) {
			return nil, w.wrapperError(wrapper, rest[0])
		}
		if argFileFlag.MatchString(word) {
			w.ask(word, "makes "+wrapper+" read arguments from a file invokr does not check; pipe the list in, or approve")
		}
		if rest = rest[1:]; !takesValue || len(rest) == 0 {
			continue
		}
		if !oneWord(rest[0], true) {
			return nil, w.wrapperError(wrapper, rest[0])
		}
		rest = rest[1:]
	}
	return w.skipOperand(wrapper, rest, rule)
}

// argFileFlag matches the option that reads the arguments from a file.
var argFileFlag = regexp.MustCompile(`^(-[0rtx]*a|--arg-file)`)

func (w *policyWalker) skipOperand(wrapper string, rest []*syntax.Word, rule wrapperRule) ([]*syntax.Word, error) {
	if len(rest) == 0 {
		return nil, nil
	}
	if _, splits := splitBraces(rest[0]); splits {
		return nil, w.wrapperError(wrapper, rest[0])
	}
	if rule.operand == nil {
		return rest, nil
	}
	if word, _ := literalWord(rest[0]); !rule.operand.MatchString(word) {
		return nil, w.wrapperError(wrapper, rest[0])
	}
	return rest[1:], nil
}

func (w *policyWalker) wrapperError(wrapper string, word *syntax.Word) error {
	return fmt.Errorf("command %q is not allowed: invokr can't tell what %s means to %s, so it can't tell which command runs; write each option separately in its usual spelling, with a fixed value", shellCommandLabel(w.line), quotePart(w.source(word)), wrapper)
}

// unquotedGlob matches a literal holding a glob character no backslash escapes.
var unquotedGlob = regexp.MustCompile(`(?s)^([^\\]|\\.)*?[*?\[]`)

// oneWord reports whether bash passes the word on as exactly one: known text
// without a brace list or glob or, where allowed, wholly quoted.
func oneWord(word *syntax.Word, allowed bool) bool {
	_, splits := splitBraces(word)
	_, literal := literalWord(word)
	return allowed && !splits && (literal || quotedWord(word)) && !hasGlob(word)
}

// hasGlob reports whether bash can replace the word with file names.
func hasGlob(word *syntax.Word) bool {
	return slices.ContainsFunc(word.Parts, func(part syntax.WordPart) bool {
		lit, ok := part.(*syntax.Lit)
		return ok && unquotedGlob.MatchString(lit.Value)
	})
}

// quotedWord reports whether a word stays one word whatever it expands to. An @
// ("$@", "${a[@]}") or an indirect ${!r} splits even inside quotes.
func quotedWord(word *syntax.Word) bool {
	return !strings.ContainsAny(wordSource(word), "@!") && !slices.ContainsFunc(word.Parts, func(part syntax.WordPart) bool {
		switch part.(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
			return false
		}
		return true
	})
}

// builtin handles a bash builtin: harmless ones pass without touching the
// allowlist, opaque ones refuse the line. It reports whether root was one.
func (w *policyWalker) builtin(root string, words []*syntax.Word, args []string, argsLiteral bool) (bool, error) {
	if slices.Contains(opaqueBuiltins, root) {
		return true, fmt.Errorf("command %q is not allowed: %q hides the command it runs; call the command directly", shellCommandLabel(w.line), root)
	}
	if !slices.Contains(harmlessBuiltins, root) {
		return false, nil
	}
	w.sawBuiltin = true
	if root == "cd" && cdLeavesWorkspace(args, argsLiteral) {
		w.demote(shellTierWrite, "changes directory outside the workspace")
	}
	if slices.ContainsFunc(nameWords(root, words, args), hasGlob) {
		w.ask(root+" "+strings.Join(args, " "), "a file in the folder can decide which name the pattern becomes; write the name out, or approve")
	}
	return true, w.builtinAssigns(root, args)
}

// nameWords returns the words of a builtin that can name a variable.
func nameWords(root string, words []*syntax.Word, args []string) []*syntax.Word {
	switch {
	case slices.Contains(assigningBuiltins, root):
		return words
	case root == "printf" && len(args) > 0 && strings.HasPrefix(args[0], "-v"):
		return words[:min(2, len(words))]
	case root == "printf":
		return words[:min(1, len(words))]
	case root == "test", root == "[":
		if at := slices.Index(args, "-v"); at >= 0 {
			return words[at+1:]
		}
	}
	return nil
}

// cdLeavesWorkspace reports whether a `cd` may land outside the workspace.
// Only one literal, non-flag, non-escaping argument keeps the read-only tier:
// bare `cd` goes to $HOME, `cd -` to $OLDPWD, a flag hides the path in a later
// argument, and a non-literal path is unknowable until bash expands it.
func cdLeavesWorkspace(args []string, argsLiteral bool) bool {
	return len(args) != 1 || !argsLiteral || strings.HasPrefix(args[0], "-") || argEscapesWorkspace(args[0])
}

// scriptOf names the file a routed root runs: the root itself for a
// script path, else an interpreter's first literal, non-flag argument.
func scriptOf(root string, args []string, argsLiteral bool) string {
	if strings.Contains(root, "/") {
		return root
	}
	if !slices.Contains(sandboxInterpreters, root) || len(args) == 0 || !argsLiteral || strings.HasPrefix(args[0], "-") {
		return ""
	}
	return args[0]
}

// route admits an interpreter or a workspace script that is not on the
// allowlist as sandboxed project code; anything else is refused with the
// allowlist, as before.
func (w *policyWalker) route(root, script string) error {
	label := shellCommandLabel(w.line)
	// allowAny without a sandbox runs project code on the host, like any other root.
	if sandboxExecCandidate(root, w.wsp, w.baseDir) && (sandboxExecReady() || !w.allowAny) {
		if !sandboxExecReady() {
			return fmt.Errorf("command %q is not allowed; %s", label, interpreterNote(root))
		}
		w.pol.sandboxExec = true
		if script != "" {
			w.pol.scripts = append(w.pol.scripts, script)
		}
		w.demote(shellTierWrite, strutil.OneLine(root)+" runs project code")
		return nil
	}
	if w.allowAny {
		if script != "" {
			w.pol.scripts = append(w.pol.scripts, script)
		}
		w.demote(shellTierWrite, strutil.OneLine(root)+" is not on the allowlist")
		return nil
	}
	msg := fmt.Sprintf(`command %q is not allowed: %q is not an allowed executable. Allowed executables: %s`, label, root, strings.Join(w.allowedList, ", "))
	switch root {
	case "mkdir", "touch", "cp", "mv", "tee":
		// Models retry these instead of switching tools; point at the file tools.
		msg += "; create or change files with edit/apply_patch (parent directories are created for you)"
	case "rm", "rmdir":
		// Deleting has no file-tool equivalent; point at editing a tracked
		// file's contents away, or git if the deletion itself is the goal.
		msg += "; deleting is not available from the shell — remove a file's contents with edit/apply_patch, or use git (`git rm`, `git checkout --`) if the file is tracked"
	case "xxd", "od", "hexdump", "strings", "less", "more", "nl", "column", "awk", "sed", "cut", "tr":
		// Models reach for these to inspect a file; point at the native tool
		// and the always-allowed inspection builtins instead.
		msg += "; to inspect a file use read_file, or cat/head/tail/grep from the shell"
	default:
		if looksLikeBuiltBinary(root, w.wsp, w.baseDir) {
			// A path the sandbox route above already rejected, or a bare name
			// that resolves to a regular executable in the workspace: either
			// way it is project code the model built, not something to exec.
			msg += "; built binaries cannot be executed directly — use `go run .` / `go run ./cmd/...` (or `go test`) instead"
		}
	}
	return errors.New(msg)
}

// redirect classifies a redirection: stderr to /dev/null or into stdout, and
// anything to /dev/null, stay read-only; stdin from a workspace file and
// heredocs feed input; every other redirect writes somewhere.
func (w *policyWalker) redirect(r *syntax.Redirect) {
	target, literal := literalWord(r.Word)
	switch r.Op {
	case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
		return
	case syntax.RdrIn:
		if !literal || argEscapesWorkspace(target) {
			w.demote(shellTierWrite, "reads from a path outside the workspace")
		}
		return
	case syntax.DplOut, syntax.DplIn:
		if literal && fdTarget(target) {
			return // a real fd dup, e.g. 2>&1
		}
		fallthrough // `ls >& out.txt` names a file, not a descriptor
	case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll:
		if literal && target == "/dev/null" {
			return
		}
		if literal {
			w.pol.written = append(w.pol.written, target)
		}
		w.demote(shellTierWrite, "redirects output to a file")
	default:
		w.demote(shellTierWrite, "uses a "+r.Op.String()+" redirect")
	}
}

// argWords renders the call's arguments for the tier rules. A word with an
// expansion is rendered as its source text; argsLiteral reports whether every
// word was a plain literal, so a rule that inspects flags can fail closed on
// a flag hiding in a variable.
func argWords(words []*syntax.Word) ([]string, bool) {
	out := make([]string, 0, len(words))
	literal := true
	for _, word := range words {
		text, ok := literalWord(word)
		if !ok {
			literal = false
			text = wordSource(word)
		}
		out = append(out, text)
	}
	return out, literal
}

// literalWord returns the word's text when it is made only of literals and
// quotes — no expansion of any kind — as bash hands it to the program.
func literalWord(word *syntax.Word) (string, bool) {
	if word == nil {
		return "", false
	}
	return literalParts(word.Parts, false)
}

func literalParts(parts []syntax.WordPart, quoted bool) (string, bool) {
	var b strings.Builder
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(unescape(p.Value, quoted))
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false // $'...' still holds escapes; fail closed
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			text, ok := literalParts(p.Parts, true)
			if !ok {
				return "", false
			}
			b.WriteString(text)
		default:
			return "", false
		}
	}
	return b.String(), true
}

// unescape drops the backslashes bash drops from a literal, so `\/etc/passwd`
// reads as the absolute path it names and `\-delete` as the flag. Inside
// double quotes only $, `, " and \ are escapable.
func unescape(lit string, quoted bool) string {
	var b strings.Builder
	for i := 0; i < len(lit); i++ {
		if lit[i] == '\\' && i+1 < len(lit) && (!quoted || strings.IndexByte("$`\"\\", lit[i+1]) >= 0) {
			i++
		}
		b.WriteByte(lit[i])
	}
	return b.String()
}

// fdTarget reports whether a dup target names a file descriptor rather than
// a file: bash accepts a digit run or "-" (close).
func fdTarget(target string) bool {
	if target == "-" {
		return true
	}
	if target == "" {
		return false
	}
	return strings.IndexFunc(target, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func wordSource(word *syntax.Word) string {
	var b strings.Builder
	_ = syntax.NewPrinter().Print(&b, word)
	return b.String()
}

// ruleInspectsFlags reports whether a root's tier depends on its flags, so a
// non-literal argument could smuggle one past classification.
func ruleInspectsFlags(root string) bool {
	rule, ok := commandRules[root]
	return ok && (rule.ReadFlags != nil || rule.MaxInputs > 0 || len(rule.WriteFlags) > 0 || len(rule.Readonly) > 0)
}

func maxTier(a, b shellTier) shellTier {
	if tierRank(b) > tierRank(a) {
		return b
	}
	return a
}

// tierWords name a tier in an approval reason.
var tierWords = map[shellTier]string{shellTierNetwork: "a network command", shellTierWrite: "a write command"}

func tierWord(t shellTier) string { return cmp.Or(tierWords[t], "read-only") }

// loaderVariables are the environment names that change which program a
// command resolves to or what it loads before running — the names that would
// let a read-only line run model-written code without an approval.
var loaderVariables = []string{"PATH", "BASH_ENV", "ENV", "IFS", "PS4", "CDPATH", "SHELLOPTS", "BASHOPTS", "NODE_OPTIONS", "PYTHONSTARTUP", "PYTHONPATH", "PERL5OPT", "PERL5LIB", "RUBYOPT", "GOFLAGS", "HOME", "XDG_CONFIG_HOME", "PAGER", "EDITOR", "VISUAL", "BROWSER", "GCONV_PATH", "SSH_ASKPASS"}

// buildToolVariables are read-only build-tool settings the model routinely
// puts in front of a command (`GOFLAGS=-mod=mod go test ./...`). They pick a
// build mode, not a program to run, so they are admitted — but only as a
// prefix on a command the allowlist already accepts, never as a bare
// assignment that would outlive the line.
var buildToolVariables = []string{"GOFLAGS", "GOOS", "GOARCH", "CGO_ENABLED", "GOWORK", "GOPROXY", "NODE_ENV", "CI"}

// plainGoFlag matches the GOFLAGS entries that only pick a build mode.
var plainGoFlag = regexp.MustCompile(`^--?(mod=(mod|readonly|vendor)|tags=[\w.,]*|buildvcs=\w+|(count|p|parallel)=\d+|timeout=\w+|(v|x|n|a|race|msan|asan|cover|short|json|trimpath|failfast)(=\w+)?)$`)

// toolchainVariable matches the names that select the tools, or the options
// of the tools, that an otherwise read-only go, cargo, npm or rg command uses.
var toolchainVariable = regexp.MustCompile(`^(GO(ROOT|TOOLDIR|TOOLCHAIN|ENV|CACHEPROG|AUTH)|GCCGO|GCCGOTOOLDIR|CC|CXX|FC|AR|PKG_CONFIG|CGO_(\w*FLAGS\w*)|GCC_EXEC_PREFIX|COMPILER_PATH|RUST(C|DOC|UP|FLAGS)\w*|CARGO\w*|(?i:npm_config_)\w*|RIPGREP_CONFIG_PATH|OPENSSL_\w+)$`)

// libraryPathVariables tell an interpreter where to find *libraries*, not
// which interpreter to run. `PYTHONPATH=. python3 tests.py` is the ordinary
// way to run a script against the workspace package, and refusing it outright
// left the model with no way to do that at all (r9 L1/1). They are still
// loader variables, so a literal prefix on one command is admitted at the
// write tier — the approver sees the line — and never as a bare assignment
// that would outlive it.
var libraryPathVariables = []string{"PYTHONPATH", "PERL5LIB"}

// allowBuildPrefixes records the `NAME=value` prefixes of one call as
// pre-approved, so the Assign nodes the walk reaches next pass the loader-name
// gate. Only literal values qualify: a non-literal value cannot be read, and
// GOFLAGS is a loader variable precisely because its value can name a program.
func (w *policyWalker) allowBuildPrefixes(c *syntax.CallExpr) {
	for _, a := range c.Assigns {
		if a.Name == nil || a.Value == nil {
			continue
		}
		value, ok := literalWord(a.Value)
		if !ok {
			continue
		}
		if a.Name.Value == "GOFLAGS" && slices.ContainsFunc(strings.Fields(value), func(flag string) bool { return !plainGoFlag.MatchString(flag) }) {
			w.ask(w.source(a), "sets go options invokr does not check; leave them out, or approve")
		}
		if slices.Contains(libraryPathVariables, a.Name.Value) {
			w.demote(shellTierWrite, "sets "+a.Name.Value+" for one command")
		} else if !slices.Contains(buildToolVariables, a.Name.Value) {
			continue
		}
		w.prefixAssigns = append(w.prefixAssigns, a)
	}
}

// assign is the one gate every variable assignment passes through: a bare
// `NAME=value`, a `NAME=value cmd` prefix, and each assignment inside a
// declare/export/local/readonly clause all reach the walk as an Assign.
func (w *policyWalker) assign(a *syntax.Assign) error {
	if a.Name == nil {
		return nil
	}
	w.arithmetic(a, a.Index)
	if slices.Contains(w.prefixAssigns, a) {
		return nil
	}
	if a.Value != nil && slices.Contains(integerVariables, a.Name.Value) && plainArithmetic.MatchString(w.source(a.Value)) {
		return nil
	}
	return w.assignsVariable(a.Name.Value)
}

// plainArithmetic matches numbers and the whole-array subscripts.
var plainArithmetic = regexp.MustCompile(`^([0-9]+|[@*]|\$[#?$!])$`)

// arithmetic gates the expressions inside n: only plain operands stay
// read-only.
func (w *policyWalker) arithmetic(n syntax.Node, exprs ...syntax.ArithmExpr) {
	for _, x := range exprs {
		if word, ok := x.(*syntax.Word); x != nil && (!ok || !plainArithmetic.MatchString(w.source(word))) {
			w.ask(w.source(n), "bash works out "+quotePart(w.source(x))+" only while running, so invokr can't check it beforehand; use a fixed number, or approve")
		}
	}
}

// assignsVariable refuses setting a name that would change which program runs
// or what it loads. Every construct that can set a variable — an Assign, a
// declare clause, read/printf -v/getopts, an assigning ${x:=y} — funnels here.
func (w *policyWalker) assignsVariable(name string) error {
	// bash accepts NAME[idx] wherever it accepts NAME, and $NAME expands to
	// element 0 -- so a subscript reaches the same variable. Normalising here
	// covers every caller rather than each spelling separately.
	name, _, _ = strings.Cut(name, "[")
	if toolchainVariable.MatchString(name) {
		w.ask(name, "sets which tools or options a build command uses, which invokr does not check; leave it out, or approve")
	}
	if slices.Contains(integerVariables, name) {
		w.ask(name, "bash calculates with whatever is assigned to it, so invokr can't check the value beforehand; use another variable name, or approve")
	}
	if !loaderVariable(name) {
		return nil
	}
	return fmt.Errorf("command %q is not allowed: setting %s would change which program runs or how it loads; use another variable name, or leave it as it is", shellCommandLabel(w.line), name)
}

// assigningBuiltins name a variable in their arguments rather than with `=`.
// Every non-flag argument is treated as a name: over-broad on purpose, since a
// flag value read as a name only ever refuses more.
// unset is one: without PATH, bash runs programs from the current directory.
var assigningBuiltins = []string{"read", "getopts", "mapfile", "readarray", "unset", "wait"}

// uncheckedName matches a variable name only bash can resolve: one held in
// another variable, or a subscript, which bash evaluates and so can run code.
var uncheckedName = regexp.MustCompile("[$`]|\\w\\[")

const uncheckedReason = "bash finds out only while running which variable or option this is, so invokr can't check it beforehand; write a plain name, put quotes around values, or approve"

func (w *policyWalker) checkName(name string) error {
	if uncheckedName.MatchString(name) {
		w.ask(name, uncheckedReason)
	}
	return w.assignsVariable(name)
}

// builtinAssigns gates the builtins that assign to a variable named in argv.
func (w *policyWalker) builtinAssigns(root string, args []string) error {
	if root == "printf" {
		return w.printfAssigns(args)
	}
	switch root {
	case "test", "[":
		w.testNames(args)
	case "set":
		w.setOptions(args)
	}
	if !slices.Contains(assigningBuiltins, root) {
		return nil
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") && !plainFlag.MatchString(arg) {
			w.ask(arg, uncheckedReason)
		}
		if err := w.checkName(flagRemainder(arg)); err != nil {
			return err
		}
	}
	return nil
}

// plainFlag matches a builtin's flags that carry at most a count or delimiter.
var plainFlag = regexp.MustCompile(`^--?([a-z]*N?[0-9.]*[,:;|/]?)$`)

// stableOperand matches the expansions that stay one operand of a test: a
// number, or a quoted word with plain text around it.
var stableOperand = regexp.MustCompile(`^(\$[#?$!]|\$\{#\w+(\[[@*]\])?\}|[\w./]*"[^"@!]*"[\w./-]*)$`)

// testNames gates the names and expansions among the operands of a test.
func (w *policyWalker) testNames(args []string) {
	for i, arg := range args {
		named := i > 0 && (args[i-1] == "-v" || strings.Contains(args[i-1], "$")) && uncheckedName.MatchString(arg)
		if named || strings.Contains(arg, "$") && !stableOperand.MatchString(arg) {
			w.ask(arg, uncheckedReason)
		}
	}
}

// plainSet matches the `set` options that only change how the line fails,
// prints or expands.
var plainSet = regexp.MustCompile(`^([-+][aefuxEvC]*|[-+][aefuxEvC]*o (pipefail|errexit|nounset|noglob|xtrace|allexport))$`)

// setOptions demotes a `set` option outside plainSet. What follows -- or the
// first plain word is data.
func (w *policyWalker) setOptions(args []string) {
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		option := args[i]
		if strings.HasSuffix(option, "o") && strings.ContainsAny(option[:1], "-+") && i+1 < len(args) {
			i++
			option += " " + args[i]
		}
		if !strings.ContainsAny(option, "-+$`") {
			return
		}
		if !plainSet.MatchString(option) {
			w.ask("set "+option, "invokr does not know what this option changes for the commands after it; leave it out, or approve")
		}
	}
}

// flagRemainder strips a flag word's leading dashes and option letters, so an
// attached name (`read -aPATH`) is gated like a detached one. A flag value read
// as a name only ever refuses more, which is the trade this file already makes.
func flagRemainder(arg string) string {
	if !strings.HasPrefix(arg, "-") {
		return arg
	}
	return strings.TrimLeft(arg, "-adeinprstuN0123456789")
}

// printfAssigns gates `printf -v NAME`, which is a general assignment.
func (w *policyWalker) printfAssigns(args []string) error {
	if len(args) > 0 && strings.ContainsAny(args[0], "$`") && (len(args) > 1 || !stableOperand.MatchString(args[0])) {
		w.ask(args[0], uncheckedReason)
	}
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-v") {
			continue
		}
		name := strings.TrimPrefix(arg, "-v")
		if name == "" && i+1 < len(args) {
			name = args[i+1]
		}
		if err := w.checkName(name); err != nil {
			return err
		}
	}
	return nil
}

// quotedAssign matches a wholly quoted "NAME=...$x...": one word whose name is
// literal. An @ is excluded because "$@" splits even inside quotes.
var quotedAssign = regexp.MustCompile(`^"(\w+)\+?=[^"@]*"$`)

// nameNotPlain matches a declared name bash expands: a brace list, a glob or a
// subscript, which it evaluates.
var nameNotPlain = regexp.MustCompile(`^[^=]*[{\[*?]`)

// integerVariables are integers from the start, so bash evaluates any value
// assigned to them as arithmetic.
var integerVariables = []string{"RANDOM", "SRANDOM", "OPTIND", "HISTCMD", "BASHPID"}

// quotedName returns the name a declaration of "NAME=...$x..." sets.
func quotedName(word *syntax.Word) (string, bool) {
	m := quotedAssign.FindStringSubmatch(wordSource(word))
	if m == nil {
		return "", false
	}
	return m[1], true
}

// declClause checks `export`/`declare`/`readonly`/`local` clauses. The names
// they assign are gated by assign; what is left is the nameref flag, which
// makes a later plain `r=...` write whatever name r holds, and a value that
// names a loader variable, which is how a nameref is pointed at one.
func (w *policyWalker) declClause(d *syntax.DeclClause) error {
	w.evaluatedDecl(d)
	for _, a := range d.Args {
		name, literal := literalWord(a.Value)
		if a.Name == nil {
			var err error
			if name, err = w.unnamedDecl(d.Variant.Value, a.Value); err != nil {
				return err
			}
			literal = true
		}
		if literal {
			if err := w.assignsVariable(name); err != nil {
				return err
			}
		}
	}
	return nil
}

// unnamedDecl checks a declaration's flag, or a quoted "NAME=value", which
// assigns like a bare one but parses without a Name. It returns that name.
func (w *policyWalker) unnamedDecl(builtin string, word *syntax.Word) (string, error) {
	flag, ok := literalWord(word)
	if !ok {
		flag, ok = quotedName(word)
	}
	if !ok || nameNotPlain.MatchString(flag) {
		return "", fmt.Errorf("command %q is not allowed: %s sets %s, but invokr can't tell which variable that is; write NAME=\"value\" with a plain name", shellCommandLabel(w.line), builtin, quotePart(wordSource(word)))
	}
	if namerefFlag(flag) {
		return "", fmt.Errorf("command %q is not allowed: %s %s declares a nameref, so a later plain assignment can set any variable; use the variable itself", shellCommandLabel(w.line), builtin, quotePart(flag))
	}
	name, _, _ := strings.Cut(flag, "=")
	return strings.TrimSuffix(name, "+"), nil
}

// evaluatedDecl demotes a declaration whose value is only known at run time:
// integers always, arrays with any value, declare's own values when they hold
// more than plain text.
func (w *policyWalker) evaluatedDecl(d *syntax.DeclClause) {
	flags, values := "", ""
	for _, a := range d.Args {
		flag, value := declParts(a)
		flags, values = flags+flag, values+value
	}
	array := values != "" && strings.ContainsAny(flags, "aA")
	special := strings.ContainsAny(values, "$`([") && !slices.Contains([]string{"export", "readonly"}, d.Variant.Value)
	if strings.Contains(flags, "i") || array || special {
		w.ask(w.source(d), "bash works out the value only while running, so invokr can't check it beforehand; use a plain NAME=value, or approve")
	}
}

// declParts returns a declaration argument's flag or its value, "=" and the
// text, or "$" when that is not literal. A bare name has neither.
func declParts(a *syntax.Assign) (flag, value string) {
	text, literal := literalWord(a.Value)
	switch {
	case a.Name == nil && strings.HasPrefix(text, "-"):
		return text, ""
	case a.Value != nil && !literal:
		return "", "$"
	case !a.Naked, a.Name == nil && strings.Contains(text, "="):
		return "", "=" + text
	}
	return "", ""
}

// namerefFlag reports whether a declare-style flag word carries -n.
func namerefFlag(flag string) bool {
	if flag == "--nameref" {
		return true
	}
	return strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && strings.Contains(flag, "n")
}

// paramExpTransforms are the ${x@OP} operators the policy allows: Q quotes and
// E unescapes into data. P re-parses the value as shell and expands it — a
// command substitution with no CmdSubst node in the AST — and A/a round-trip
// through declare, so both are refused.
var paramExpTransforms = []string{"Q", "E"}

// paramExp gates a parameter expansion: the assigning forms set a variable, and
// the @-transforms can execute the value.
func (w *policyWalker) paramExp(p *syntax.ParamExp) error {
	w.paramFields(p)
	if p.Exp == nil {
		return nil
	}
	switch p.Exp.Op {
	case syntax.AssignUnset, syntax.AssignUnsetOrNull:
		if p.Param != nil {
			return w.assignsVariable(p.Param.Value)
		}
	case syntax.OtherParamOps:
		op, ok := literalWord(p.Exp.Word)
		if !ok || !slices.Contains(paramExpTransforms, op) {
			return fmt.Errorf("command %q is not allowed: invokr can't check what %s turns the value into; use a plain ${name}", shellCommandLabel(w.line), quotePart(w.source(p)))
		}
	}
	return nil
}

// paramFields demotes an expansion that evaluates a subscript or offset, one
// that reads a name out of a variable, and one using a field unknown here.
func (w *policyWalker) paramFields(p *syntax.ParamExp) {
	w.arithmetic(p, p.Index)
	if p.Slice != nil {
		w.arithmetic(p, p.Slice.Offset, p.Slice.Length)
	}
	if p.Excl && p.Names == 0 && !listsKeys(p) {
		w.ask(w.source(p), "bash takes the variable's name from another variable while running, so invokr can't check it beforehand; name the variable directly, or approve")
	}
	known := syntax.ParamExp{Dollar: p.Dollar, Rbrace: p.Rbrace, Short: p.Short, Excl: p.Excl, Length: p.Length, Param: p.Param, Index: p.Index, Slice: p.Slice, Repl: p.Repl, Names: p.Names, Exp: p.Exp}
	if !reflect.DeepEqual(*p, known) {
		w.ask(w.source(p), "invokr does not know this kind of expansion; use a plain ${name}, or approve")
	}
}

// listsKeys reports whether p is exactly ${!a[@]}, an array's keys.
func listsKeys(p *syntax.ParamExp) bool {
	index, ok := p.Index.(*syntax.Word)
	return ok && p.Slice == nil && p.Repl == nil && p.Exp == nil && strings.Trim(wordSource(index), "@*") == ""
}

func loaderVariable(name string) bool {
	return slices.Contains(loaderVariables, name) || slices.ContainsFunc(loaderPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

// loaderPrefixes cover families too large to list: every GIT_* name can point
// git at a config, directory or helper that runs a command (GIT_EXTERNAL_DIFF,
// GIT_CONFIG_KEY_0=core.fsmonitor, GIT_DIR, GIT_SSH_COMMAND, ...).
var loaderPrefixes = []string{"LD_", "DYLD_", "GIT_", "LESS"}
