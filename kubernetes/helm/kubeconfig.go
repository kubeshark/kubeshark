package helm

import (
	"sync"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kubeshark/kubeshark/kubernetes"
)

// Helm's own config flags read a $KUBECONFIG path list as a single file name.
type restClientGetter struct {
	loader clientcmd.ClientConfig

	mu              sync.Mutex
	discoveryClient discovery.CachedDiscoveryInterface
	restMapper      meta.RESTMapper
}

func newRESTClientGetter(kubeConfigPath string, contextName string, namespace string) *restClientGetter {
	return &restClientGetter{loader: kubernetes.LoadClientConfig(kubeConfigPath, contextName, namespace)}
}

func (g *restClientGetter) ToRESTConfig() (*rest.Config, error) {
	return g.loader.ClientConfig()
}

func (g *restClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.discoveryClientLocked()
}

func (g *restClientGetter) discoveryClientLocked() (discovery.CachedDiscoveryInterface, error) {
	if g.discoveryClient != nil {
		return g.discoveryClient, nil
	}

	config, err := g.ToRESTConfig()
	if err != nil {
		return nil, err
	}

	client, err := discovery.NewDiscoveryClientForConfig(config)
	if err != nil {
		return nil, err
	}

	g.discoveryClient = memory.NewMemCacheClient(client)
	return g.discoveryClient, nil
}

func (g *restClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.restMapper != nil {
		return g.restMapper, nil
	}

	client, err := g.discoveryClientLocked()
	if err != nil {
		return nil, err
	}

	g.restMapper = restmapper.NewDeferredDiscoveryRESTMapper(client)
	return g.restMapper, nil
}

func (g *restClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	return g.loader
}
