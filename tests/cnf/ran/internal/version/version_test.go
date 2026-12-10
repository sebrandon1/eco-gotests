//go:build unit_test

package version

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

//nolint:funlen
func TestIsVersionStringInRange(t *testing.T) {
	testCases := []struct {
		version          string
		minimum          string
		maximum          string
		expectedResult   bool
		wantErrSubstring string // if non-empty, err must contain this substring; if empty, err must be nil
	}{
		{
			version:        "4.16.0",
			minimum:        "4.10.0-0",
			maximum:        "",
			expectedResult: true,
		},
		{
			version:        "4.16.0",
			minimum:        "",
			maximum:        "4.21.0-0",
			expectedResult: true,
		},
		{
			version:        "4.16.0",
			minimum:        "4.10.0-0",
			maximum:        "4.21.0-0",
			expectedResult: true,
		},
		{
			version:        "4.16.0",
			minimum:        "4.20.0-0",
			maximum:        "",
			expectedResult: false,
		},
		{
			version:        "4.16.0",
			minimum:        "",
			maximum:        "4.11.0-0",
			expectedResult: false,
		},
		{
			version:        "4.16.0",
			minimum:        "4.10.0-0",
			maximum:        "4.16.0-0",
			expectedResult: false,
		},
		{
			version:        "4.16.0",
			minimum:        "4.0.0-0",
			maximum:        "5.1.0-0",
			expectedResult: true,
		},
		{
			version:        "4.16.0",
			minimum:        "3.0.0-0",
			maximum:        "4.1.0-0",
			expectedResult: false,
		},
		{
			version:          "4.16.0",
			minimum:          "invalid minimum",
			maximum:          "",
			expectedResult:   false,
			wantErrSubstring: "invalid minimum provided: 'invalid minimum'",
		},
		{
			version:          "4.16.0",
			minimum:          "",
			maximum:          "invalid maximum",
			expectedResult:   false,
			wantErrSubstring: "invalid maximum provided: 'invalid maximum'",
		},
		{
			version:        "",
			minimum:        "3.0.0-0",
			maximum:        "4.1.0-0",
			expectedResult: false,
		},
		{
			version:        "",
			minimum:        "3.0.0-0",
			maximum:        "",
			expectedResult: true,
		},
		{
			version:        "4.20.0-20251212.151256",
			minimum:        "4.20.0",
			maximum:        "",
			expectedResult: false,
		},
		{
			version:        "4.20.0-20251212.151256",
			minimum:        "4.20.0-0",
			maximum:        "",
			expectedResult: true,
		},
		{
			version:        "v4.16.5",
			minimum:        "4.16.0-0",
			maximum:        "",
			expectedResult: true,
		},
		// Explicit exclusive maximum: v < 4.18.0-0 (4.18.0 release is out).
		{
			version:        "4.17.5",
			minimum:        "",
			maximum:        "4.18.0-0",
			expectedResult: true,
		},
		{
			version:        "4.18.0",
			minimum:        "",
			maximum:        "4.18.0-0",
			expectedResult: false,
		},
		{
			version:        "4.18.5",
			minimum:        "",
			maximum:        "4.18.0-0",
			expectedResult: false,
		},
	}

	for _, testCase := range testCases {
		result, err := IsVersionStringInRange(testCase.version, testCase.minimum, testCase.maximum)

		assert.Equal(t, testCase.expectedResult, result)

		if testCase.wantErrSubstring != "" {
			assert.Error(t, err)
			assert.ErrorContains(t, err, testCase.wantErrSubstring)
		} else {
			assert.NoError(t, err)
		}
	}
}

//nolint:funlen
func TestGetClusterName(t *testing.T) {
	testCases := []struct {
		name           string
		clusters       map[string]*clientcmdapi.Cluster
		currentCluster string
		expectedName   string
		expectedError  bool
	}{
		{
			name:           "api hostname",
			clusters:       map[string]*clientcmdapi.Cluster{"c1": {Server: "https://api.spoke1.example.com:6443"}},
			currentCluster: "c1",
			expectedName:   "spoke1",
		},
		{
			name:           "api-int hostname",
			clusters:       map[string]*clientcmdapi.Cluster{"c1": {Server: "https://api-int.spoke1.example.com:6443"}},
			currentCluster: "c1",
			expectedName:   "spoke1",
		},
		{
			name: "IP server with tls-server-name",
			clusters: map[string]*clientcmdapi.Cluster{"c1": {
				Server: "https://192.0.2.16:6443", TLSServerName: "api.spoke1.example.com",
			}},
			currentCluster: "c1",
			expectedName:   "spoke1",
		},
		{
			name:           "IP server without tls-server-name",
			clusters:       map[string]*clientcmdapi.Cluster{"c1": {Server: "https://192.0.2.16:6443"}},
			currentCluster: "c1",
			expectedError:  true,
		},
		{
			name:           "IPv6 server without tls-server-name",
			clusters:       map[string]*clientcmdapi.Cluster{"c1": {Server: "https://[2001:db8::16]:6443"}},
			currentCluster: "c1",
			expectedError:  true,
		},
		{
			name:           "hostname without dots",
			clusters:       map[string]*clientcmdapi.Cluster{"c1": {Server: "https://localhost:6443"}},
			currentCluster: "c1",
			expectedError:  true,
		},
		{
			name:           "hostname without api prefix",
			clusters:       map[string]*clientcmdapi.Cluster{"c1": {Server: "https://console.spoke1.example.com:6443"}},
			currentCluster: "c1",
			expectedError:  true,
		},
		{
			name: "current context selects the cluster",
			clusters: map[string]*clientcmdapi.Cluster{
				"c1": {Server: "https://api.spoke1.example.com:6443"},
				"c2": {Server: "https://api.spoke2.example.com:6443"},
			},
			currentCluster: "c2",
			expectedName:   "spoke2",
		},
		{
			name:         "single cluster without current context",
			clusters:     map[string]*clientcmdapi.Cluster{"c1": {Server: "https://api.spoke1.example.com:6443"}},
			expectedName: "spoke1",
		},
		{
			name: "several clusters without current context",
			clusters: map[string]*clientcmdapi.Cluster{
				"c1": {Server: "https://api.spoke1.example.com:6443"},
				"c2": {Server: "https://api.spoke2.example.com:6443"},
			},
			expectedError: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			config := clientcmdapi.NewConfig()
			config.Clusters = testCase.clusters

			for clusterName := range testCase.clusters {
				config.Contexts[clusterName] = &clientcmdapi.Context{Cluster: clusterName}
			}

			config.CurrentContext = testCase.currentCluster

			kubeconfigPath := filepath.Join(t.TempDir(), "kubeconfig")
			assert.NoError(t, clientcmd.WriteToFile(*config, kubeconfigPath))

			clusterName, err := GetClusterName(kubeconfigPath)
			if testCase.expectedError {
				assert.Error(t, err)

				return
			}

			assert.NoError(t, err)
			assert.Equal(t, testCase.expectedName, clusterName)
		})
	}
}

func TestGetClusterNameMissingFile(t *testing.T) {
	_, err := GetClusterName(filepath.Join(t.TempDir(), "missing"))
	assert.Error(t, err)
}
