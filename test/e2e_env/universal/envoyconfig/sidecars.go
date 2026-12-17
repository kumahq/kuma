package envoyconfig

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	meshopentelemetrybackend "github.com/kumahq/kuma/v3/pkg/core/resources/apis/meshopentelemetrybackend/api/v1alpha1"
	core_model "github.com/kumahq/kuma/v3/pkg/core/resources/model"
	meshaccesslog "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshaccesslog/api/v1alpha1"
	meshcircuitbreaker "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshcircuitbreaker/api/v1alpha1"
	meshfaultinjection "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshfaultinjection/api/v1alpha1"
	meshhealthcheck "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshhealthcheck/api/v1alpha1"
	meshhttproute "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshhttproute/api/v1alpha1"
	meshloadbalancing "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshloadbalancingstrategy/api/v1alpha1"
	meshmetric "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshmetric/api/v1alpha1"
	meshproxypatch "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshproxypatch/api/v1alpha1"
	meshratelimit "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshratelimit/api/v1alpha1"
	meshretry "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshretry/api/v1alpha1"
	meshtimeout "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtimeout/api/v1alpha1"
	meshtls "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtls/api/v1alpha1"
	meshtrafficpermission "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtrafficpermission/api/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/test"
	"github.com/kumahq/kuma/v3/pkg/test/matchers"
	"github.com/kumahq/kuma/v3/pkg/test/resources/builders"
	. "github.com/kumahq/kuma/v3/test/framework"
	"github.com/kumahq/kuma/v3/test/framework/client"
	"github.com/kumahq/kuma/v3/test/framework/envs/universal"
)

const (
	meshName     = "envoyconfig"
	identityName = "envoyconfig-identity"
)

// allowAllTrafficPermission resolves the trust domain at install time: the
// cluster does not exist yet while the spec tree is being built.
func allowAllTrafficPermission() InstallFunc {
	return func(cluster Cluster) error {
		return MeshTrafficPermissionAllowAllUniversalWorkloadIdentity(
			meshName,
			MeshIdentityTrustDomain(meshName, cluster),
		)(cluster)
	}
}

func Sidecars() {
	BeforeAll(SetupSidecarCluster)

	AfterEachFailure(AfterSidecarFailure)

	E2EAfterAll(CleanupAfterSidecarSuite)

	E2EAfterEach(CleanupAfterSidecarTest(
		meshtimeout.MeshTimeoutResourceTypeDescriptor,
		meshaccesslog.MeshAccessLogResourceTypeDescriptor,
		meshfaultinjection.MeshFaultInjectionResourceTypeDescriptor,
		meshratelimit.MeshRateLimitResourceTypeDescriptor,
		meshtls.MeshTLSResourceTypeDescriptor,
		meshhealthcheck.MeshHealthCheckResourceTypeDescriptor,
		meshcircuitbreaker.MeshCircuitBreakerResourceTypeDescriptor,
		meshhttproute.MeshHTTPRouteResourceTypeDescriptor,
		meshretry.MeshRetryResourceTypeDescriptor,
		meshloadbalancing.MeshLoadBalancingStrategyResourceTypeDescriptor,
		meshmetric.MeshMetricResourceTypeDescriptor,
		meshproxypatch.MeshProxyPatchResourceTypeDescriptor,
		meshtrafficpermission.MeshTrafficPermissionResourceTypeDescriptor,
		meshopentelemetrybackend.MeshOpenTelemetryBackendResourceTypeDescriptor,
	))

	DescribeTable("should generate proper Envoy config",
		TestSidecarConfig,
		test.EntriesForFolder(filepath.Join("sidecars", "meshtimeout"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshaccesslog"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshfaultinjection"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshratelimit"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshtls"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshcircuitbreaker"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshretry"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshloadbalancingstrategy"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshtrafficpermission"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshmetric"), "envoyconfig"),
		test.EntriesForFolder(filepath.Join("sidecars", "meshproxypatch"), "envoyconfig"),
	)
}

func TestSidecarConfig(inputFile string) {
	// given
	input, err := os.ReadFile(inputFile)
	Expect(err).ToNot(HaveOccurred())

	// when
	if len(input) > 0 {
		Expect(universal.Cluster.Install(YamlUniversal(string(input)))).To(Succeed())
	}
	waitForShadowPolicyEffect(string(input), meshName, "demo-client", "test-server")

	// then
	Eventually(func(g Gomega) {
		g.Expect(getConfig(meshName, "demo-client")).To(matchers.MatchGoldenJSON(strings.Replace(inputFile, "input.yaml", "demo-client.golden.json", 1)))
		g.Expect(getConfig(meshName, "test-server")).To(matchers.MatchGoldenJSON(strings.Replace(inputFile, "input.yaml", "test-server.golden.json", 1)))
	}).Should(Succeed())
}

func SetupSidecarCluster() {
	err := NewClusterSetup().
		Install(
			Yaml(
				builders.Mesh().
					WithName(meshName),
			),
		).
		Install(MeshIdentityBundled(meshName, identityName)).
		Install(allowAllTrafficPermission()).
		Install(DemoClientUniversal("demo-client", meshName,
			WithTransparentProxy(true),
			WithDpEnvs(map[string]string{
				"KUMA_DATAPLANE_RUNTIME_WORK_DIR":     "/tmp",
				"KUMA_DATAPLANE_RUNTIME_IPV6_ENABLED": "false",
			})),
		).
		Install(TestServerUniversal("test-server", meshName,
			WithArgs([]string{"echo", "--instance", "universal-1"}),
			WithDpEnvs(map[string]string{
				"KUMA_DATAPLANE_RUNTIME_WORK_DIR":     "/tmp",
				"KUMA_DATAPLANE_RUNTIME_IPV6_ENABLED": "false",
			}),
		),
		).
		Setup(universal.Cluster)
	Expect(err).ToNot(HaveOccurred())

	waitMeshServiceReady(meshName, "demo-client")
	waitMeshServiceReady(meshName, "test-server")

	Eventually(func(g Gomega) {
		_, err := client.CollectEchoResponse(universal.Cluster, "demo-client", "test-server.svc.mesh.local")
		g.Expect(err).ToNot(HaveOccurred())
	}).Should(Succeed())
}

func CleanupAfterSidecarTest(policies ...core_model.ResourceTypeDescriptor) func() {
	return cleanupAfterTest(meshName, []string{"demo-client", "test-server"}, allowAllTrafficPermission(), policies...)
}

func CleanupAfterSidecarSuite() {
	Expect(universal.Cluster.DeleteMeshApps(meshName)).To(Succeed())
	Expect(universal.Cluster.DeleteMesh(meshName)).To(Succeed())
}

func AfterSidecarFailure() {
	DebugUniversal(universal.Cluster, meshName)
}
