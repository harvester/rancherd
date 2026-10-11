package upgrade

import (
	"github.com/harvester/rancherd/pkg/rancherd"
	"github.com/spf13/cobra"
)

func NewUpgrade() *cobra.Command {
	u := &Upgrade{}
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade Kubernetes",
		Long:  "Upgrade Kubernetes. \nNOTE: This is not a general purpose command. It is only called by harvester upgrade controller to trigger rke2 upgrades",
		RunE:  u.Run,
	}

	cmd.Flags().StringVarP(&u.RancherOSVersion, "rancher-os-version", "o", "latest", "Target RancherOS version")
	cmd.Flags().StringVarP(&u.KubernetesVersion, "kubernetes-version", "k", "stable", "Target Kubernetes version")
	cmd.Flags().BoolVarP(&u.Force, "force", "f", false, "Run without prompting for confirmation")

	return cmd
}

type Upgrade struct {
	RancherOSVersion  string
	KubernetesVersion string
	Force             bool
}

func (b *Upgrade) Run(cmd *cobra.Command, _ []string) error {
	r := rancherd.New(rancherd.Config{
		Force:      b.Force,
		DataDir:    rancherd.DefaultDataDir,
		ConfigPath: rancherd.DefaultConfigFile,
	})
	return r.Upgrade(cmd.Context(), rancherd.UpgradeConfig{
		KubernetesVersion: b.KubernetesVersion,
		RancherOSVersion:  b.RancherOSVersion,
	})
}
