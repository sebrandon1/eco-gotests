package version

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/Masterminds/semver/v3"
	configv1 "github.com/openshift/api/config/v1"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/argocd"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/clients"
	"github.com/rh-ecosystem-edge/eco-goinfra/pkg/olm"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/cnf/ran/internal/ranparam"
	"github.com/rh-ecosystem-edge/eco-gotests/tests/internal/cluster"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/klog/v2"
)

// GetOCPVersion uses the cluster version on a given cluster to find the latest OCP version, returning the desired
// version if the latest version could not be found.
func GetOCPVersion(client *clients.Settings) (string, error) {
	clusterVersion, err := cluster.GetOCPClusterVersion(client)
	if err != nil {
		return "", err
	}

	// Workaround for an issue in eco-goinfra where builder.Object is nil even when Pull returns a nil error.
	if clusterVersion.Object == nil {
		return "", fmt.Errorf("failed to get ClusterVersion object")
	}

	histories := clusterVersion.Object.Status.History
	for i := len(histories) - 1; i >= 0; i-- {
		if histories[i].State == configv1.CompletedUpdate {
			return histories[i].Version, nil
		}
	}

	klog.V(ranparam.LogLevel).Info("No completed cluster version found in history, returning desired version")

	return clusterVersion.Object.Status.Desired.Version, nil
}

// GetClusterName extracts the cluster name from the provided kubeconfig. It uses the cluster of the current context,
// or the only cluster when there is no current context. The name is parsed from the API host, which must look like
// api.<cluster-name>.<base-domain>. When the cluster sets tls-server-name, as kubeconfigs that point at a node IP do,
// that name is used instead of the server URL's host.
func GetClusterName(kubeconfigPath string) (string, error) {
	rawConfig, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: kubeconfigPath},
		&clientcmd.ConfigOverrides{}).RawConfig()
	if err != nil {
		return "", fmt.Errorf("failed to load kubeconfig at %s: %w", kubeconfigPath, err)
	}

	cluster, err := kubeconfigCluster(rawConfig)
	if err != nil {
		return "", fmt.Errorf("could not get cluster name for kubeconfig at %s: %w", kubeconfigPath, err)
	}

	host := cluster.TLSServerName
	if host == "" {
		serverURL, err := url.Parse(cluster.Server)
		if err != nil {
			return "", fmt.Errorf("could not parse server %q in kubeconfig at %s: %w", cluster.Server, kubeconfigPath, err)
		}

		host = serverURL.Hostname()
	}

	clusterName, err := clusterNameFromAPIHost(host)
	if err != nil {
		return "", fmt.Errorf("could not get cluster name for kubeconfig at %s: %w", kubeconfigPath, err)
	}

	klog.V(ranparam.LogLevel).Infof("cluster name %s found for kubeconfig at %s", clusterName, kubeconfigPath)

	return clusterName, nil
}

// kubeconfigCluster returns the cluster of the current context, or the only cluster when there is no current context.
func kubeconfigCluster(rawConfig clientcmdapi.Config) (*clientcmdapi.Cluster, error) {
	if kubeContext, ok := rawConfig.Contexts[rawConfig.CurrentContext]; ok {
		if cluster, ok := rawConfig.Clusters[kubeContext.Cluster]; ok {
			return cluster, nil
		}

		return nil, fmt.Errorf("current context %q refers to missing cluster %q",
			rawConfig.CurrentContext, kubeContext.Cluster)
	}

	if len(rawConfig.Clusters) != 1 {
		return nil, fmt.Errorf("no current context and %d clusters to choose from", len(rawConfig.Clusters))
	}

	for _, cluster := range rawConfig.Clusters {
		return cluster, nil
	}

	return nil, errors.New("no clusters found")
}

// clusterNameFromAPIHost returns <cluster-name> from an API host of the form api.<cluster-name>.<base-domain> or
// api-int.<cluster-name>.<base-domain>.
func clusterNameFromAPIHost(host string) (string, error) {
	if net.ParseIP(host) != nil {
		return "", fmt.Errorf("server host %s is an IP address and tls-server-name is not set; "+
			"set tls-server-name or the cluster name (for example ECO_CNF_RAN_SPOKE1_NAME)", host)
	}

	labels := strings.Split(host, ".")
	if len(labels) < 3 || (labels[0] != "api" && labels[0] != "api-int") || labels[1] == "" {
		return "", fmt.Errorf("host %q is not of the form api.<cluster-name>.<base-domain>", host)
	}

	return labels[1], nil
}

// GetOperatorVersionFromCsv returns operator version from csv, or an empty string if no CSV for the provided operator
// is found.
func GetOperatorVersionFromCsv(client *clients.Settings, operatorName, operatorNamespace string) (string, error) {
	csv, err := olm.ListClusterServiceVersion(client, operatorNamespace)
	if err != nil {
		return "", err
	}

	for _, csv := range csv {
		if strings.Contains(csv.Object.Name, operatorName) {
			return csv.Object.Spec.Version.String(), nil
		}
	}

	return "", fmt.Errorf("could not find version for operator %s in namespace %s", operatorName, operatorNamespace)
}

// GetZTPVersionFromArgoCd is used to fetch the version of the ztp-site-generate init container.
func GetZTPVersionFromArgoCd(client *clients.Settings, name, namespace string) (string, error) {
	containerImage, err := GetZTPSiteGenerateImage(client)
	if err != nil {
		return "", err
	}

	colonSplit := strings.Split(containerImage, ":")
	ztpVersion := colonSplit[len(colonSplit)-1]

	if ztpVersion == "latest" {
		klog.V(ranparam.LogLevel).Info("ztp-site-generate version tag was 'latest', returning empty version")

		return "", nil
	}

	// The format here will be like vX.Y.Z so we need to remove the v at the start.
	if len(ztpVersion) < 2 || ztpVersion[0] != 'v' {
		return "", fmt.Errorf("unexpected ztp-site-generate version tag %q", ztpVersion)
	}

	return ztpVersion[1:], nil
}

// GetZTPSiteGenerateImage returns the image used for the ztp-site-generate init container. It takes this from the Argo
// CD resource.
func GetZTPSiteGenerateImage(client *clients.Settings) (string, error) {
	gitops, err := argocd.Pull(client, ranparam.OpenshiftGitOpsNamespace, ranparam.OpenshiftGitOpsNamespace)
	if err != nil {
		return "", err
	}

	// argocd.Pull can return a nil Definition when Get fails with a non-NotFound error (Exists treats that as
	// present). Guard so hub config init logs an error instead of panicking.
	if gitops == nil || gitops.Definition == nil {
		return "", errors.New("argocd object is nil after pull; cannot read ztp-site-generate image")
	}

	for _, container := range gitops.Definition.Spec.Repo.InitContainers {
		// Match both the `ztp-site-generator` and `ztp-site-generate` images since which one matches is version
		// dependent.
		if strings.Contains(container.Image, "ztp-site-gen") {
			return container.Image, nil
		}
	}

	return "", errors.New("unable to identify ZTP site generate image")
}

// IsVersionStringInRange reports whether version satisfies minimum <= version < maximumUpper using SemVer 2.0
// (github.com/Masterminds/semver/v3).
//
// minimum: empty means no lower bound. For a lower bound that must include pre-releases of X.Y.0 (e.g. OCP
// 4.20.0-20251212...), pass X.Y.0-0 — the lowest pre-release of X.Y.0. Plain X.Y.0 excludes pre-releases of X.Y.0.
//
// maximum: empty means no upper bound. Otherwise maximum is exclusive: the interval is minimum <= v < maximum
// (half-open). Non-empty bounds use the same rules as version: trim an optional leading v, then parse with
// github.com/Masterminds/semver/v3. Callers must pass semver-compatible strings (e.g. lower bound "4.16.0-0",
// exclusive upper "4.21.0-0").
//
// If version is not a valid semver string and maximum is empty, the function returns (true, nil) for compatibility
// with legacy call sites (e.g. empty or non-semver operator tags with no upper bound). Callers that require a parsed
// version should validate the string separately or pass a non-empty maximum so the result is (false, nil).
func IsVersionStringInRange(version, minimum, maximum string) (bool, error) {
	var minV *semver.Version

	if minimum != "" {
		parsed, err := semver.NewVersion(trimSemverVPrefix(minimum))
		if err != nil {
			return false, fmt.Errorf("invalid minimum provided: '%s'", minimum)
		}

		minV = parsed
	}

	var maxExclusive *semver.Version

	if maximum != "" {
		parsed, err := semver.NewVersion(trimSemverVPrefix(maximum))
		if err != nil {
			return false, fmt.Errorf("invalid maximum provided: '%s'", maximum)
		}

		maxExclusive = parsed
	}

	parsedVersion, err := semver.NewVersion(trimSemverVPrefix(version))
	if err != nil {
		if maximum == "" {
			klog.V(ranparam.LogLevel).Infof(
				"IsVersionStringInRange: unparsable version %q, returning (true, nil) for legacy no-upper-bound behavior: %v",
				version, err)

			return true, nil
		}

		return false, nil
	}

	if minV != nil && parsedVersion.LessThan(minV) {
		return false, nil
	}

	if maxExclusive != nil && !parsedVersion.LessThan(maxExclusive) {
		return false, nil
	}

	return true, nil
}

func trimSemverVPrefix(s string) string {
	return strings.TrimPrefix(strings.TrimSpace(s), "v")
}
