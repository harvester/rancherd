package localcluster

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/harvester/rancherd/pkg/localcluster"
)

func NewSetLocalClusterConditions() *cobra.Command {
	s := &SetLocalClusterConditions{}
	cmd := &cobra.Command{
		Use:    "set-local-cluster-conditions",
		Short:  "Set the conditions of the local cluster that an embedded Rancher does not report",
		Hidden: true,
		RunE:   s.Run,
	}

	cmd.Flags().StringVar(&s.Kubeconfig, "kubeconfig", os.Getenv("KUBECONFIG"), "Kubeconfig file")

	return cmd
}

type SetLocalClusterConditions struct {
	Kubeconfig string
}

func (s *SetLocalClusterConditions) Run(cmd *cobra.Command, _ []string) error {
	return localcluster.SetConditions(cmd.Context(), s.Kubeconfig)
}
