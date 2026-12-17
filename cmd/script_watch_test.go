package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/kubeshark/kubeshark/config"
	"github.com/kubeshark/kubeshark/config/configStructs"
	"github.com/kubeshark/kubeshark/kubernetes"
	"github.com/kubeshark/kubeshark/misc"
)

func TestWatchScriptsWithOnlySources(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "scripts")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}

	previousConfig := config.Config
	t.Cleanup(func() { config.Config = previousConfig })
	config.Config.Scripting = configStructs.ScriptingConfig{Sources: []string{source}}
	config.Config.Tap.Release.Namespace = "default"

	const code = "// Example\nvar example = true;\n"
	synced := make(chan struct{})
	var syncOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cm := v1.ConfigMap{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
			ObjectMeta: metav1.ObjectMeta{Name: kubernetes.SELF_RESOURCES_PREFIX + kubernetes.SUFFIX_CONFIG_MAP, Namespace: "default"},
			Data:       map[string]string{kubernetes.CONFIG_SCRIPTING_SCRIPTS: "{}"},
		}
		if r.Method == http.MethodPut {
			body, err := io.ReadAll(r.Body)
			if err == nil {
				err = runtime.DecodeInto(scheme.Codecs.UniversalDeserializer(), body, &cm)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				t.Error(err)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(cm); err != nil {
			t.Error(err)
		}
		if r.Method == http.MethodPut {
			var scripts map[int64]misc.ConfigMapScript
			if err := json.Unmarshal([]byte(cm.Data[kubernetes.CONFIG_SCRIPTING_SCRIPTS]), &scripts); err != nil {
				t.Error(err)
			} else if scripts[0].Code == code {
				syncOnce.Do(func() { close(synced) })
			}
		}
	}))
	defer server.Close()

	kubeconfig := filepath.Join(dir, "kubeconfig")
	if err := clientcmd.WriteToFile(clientcmdapi.Config{
		Clusters:       map[string]*clientcmdapi.Cluster{"test": {Server: server.URL}},
		Contexts:       map[string]*clientcmdapi.Context{"test": {Cluster: "test"}},
		CurrentContext: "test",
	}, kubeconfig); err != nil {
		t.Fatal(err)
	}
	provider, err := kubernetes.NewProvider(kubeconfig, "")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	watchScripts(ctx, provider, false)

	// Move a complete script into the watched directory as editors can do on save.
	pending := filepath.Join(dir, "example.js")
	if err := os.WriteFile(pending, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(pending, filepath.Join(source, "example.js")); err != nil {
		t.Fatal(err)
	}

	select {
	case <-synced:
	case <-ctx.Done():
		t.Fatal("script added to scripting.sources was not synced")
	}
}
