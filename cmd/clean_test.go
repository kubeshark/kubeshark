package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kubeshark/kubeshark/config"
)

func TestCleanReportsUninstallError(t *testing.T) {
	previousConfig := config.Config
	t.Cleanup(func() { config.Config = previousConfig })
	config.Config.Kube.ConfigPathStr = filepath.Join(t.TempDir(), "missing-kubeconfig")
	config.Config.Tap.Release.Name = "kubeshark"
	config.Config.Tap.Release.Namespace = "default"
	t.Setenv("HELM_DRIVER", "")

	err := cleanCmd.RunE(cleanCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "missing-kubeconfig") {
		t.Fatalf("clean error = %v, want an error identifying the missing kubeconfig", err)
	}
}
