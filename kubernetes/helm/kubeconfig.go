package helm

import (
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kubeshark/kubeshark/kubernetes"
)

// restClientGetter loads kubeconfig the same way as the Kubernetes provider. Helm's own
// config flags read a $KUBECONFIG path list as a single file name.
type restClientGetter struct {
	loader clientcmd.ClientConfig
}

func newRESTClientGetter(kubeConfigPath string, contextName string, namespace string) *restClientGetter {
	return &restClientGetter{loader: kubernetes.LoadClientConfig(kubeConfigPath, contextName, namespace)}
}

func (g *restClientGetter) ToRESTConfig() (*rest.Config, error) {
	return g.loader.ClientConfig()
}

func (g *restClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	config, err := g.ToRESTConfig()
	if err != nil {
		return nil, err
	}

	client, err := discovery.NewDiscoveryClientForConfig(config)
	if err != nil {
		return nil, err
	}

	return memory.NewMemCacheClient(client), nil
}

func (g *restClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	client, err := g.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}

	return restmapper.NewDeferredDiscoveryRESTMapper(client), nil
}

func (g *restClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	return g.loader
}
