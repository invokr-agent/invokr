package cmd

import (
	"fmt"
	"github.com/invokr-agent/invokr/platform/runtime"
	"github.com/invokr-agent/invokr/tools/system/retrieval"
	"github.com/invokr-agent/invokr/tools/system/workspace"

	"github.com/spf13/cobra"
)

func NewIndexCmd(services func() (runtime.Services, error)) *cobra.Command {
	var allowLarge bool
	cmd := &cobra.Command{
		Use:     "index",
		Short:   "Build the retrieval index over the workspace",
		Long:    "The optional retrieval tool (name it in tools.core) searches workspace\n.md and .txt files, not code, mirrored into the memory\nstore as doc records. Building them up front makes the first search in\na session fast; without it the workspace is indexed lazily, and very\nlarge workspaces are skipped unless --allow-large says otherwise.\n\nRe-running it re-syncs changed docs and prunes records whose files\nare gone.",
		Example: "  invokr index\n  invokr index --allow-large\n  invokr index status",
		Args:    cobra.NoArgs,
		GroupID: groupInspect,
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := services()
			if err != nil {
				return err
			}
			retrievalSvc := newRetrieval(svc)
			result, err := retrievalSvc.BuildIndex(cmd.Context(), retrieval.BuildOptions{AllowLarge: allowLarge})
			if err != nil {
				return err
			}
			// Index build is the primary side effect; don't fail the command if
			// writing the success message fails (e.g. a closed stdout pipe).
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "indexed %d sources at %s\n", result.SourceCount, result.IndexPath)
			return nil
		},
	}
	cmd.Flags().BoolVar(&allowLarge, "allow-large", false, "Index the workspace even if it is above the size limit that normally skips it")
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show how many docs are indexed and when they last synced",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := services()
			if err != nil {
				return err
			}
			count, last, err := newRetrieval(svc).IndexStatus(cmd.Context())
			if err != nil {
				return err
			}
			out, synced := cmd.OutOrStdout(), ""
			if !last.IsZero() {
				synced = ", last synced " + newRenderer(out).when(last)
			}
			if count == 0 {
				synced = "; run `invokr index` to build it"
			}
			_, err = fmt.Fprintf(out, "%d doc records%s\n", count, synced)
			return err
		},
	})
	return cmd
}

func newRetrieval(svc runtime.Services) *retrieval.Service {
	return retrieval.NewService(svc.App, svc.Memory, svc.Events, workspace.NewWorkspacePolicy(svc.App.Workspace))
}
