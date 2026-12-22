package cla_test

import (
	"context"
	"time"

	envoy_cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/protobuf/proto"

	"github.com/kumahq/kuma/v3/pkg/core/xds"
	core_metrics "github.com/kumahq/kuma/v3/pkg/metrics"
	plugins_xds "github.com/kumahq/kuma/v3/pkg/plugins/policies/core/xds"
	"github.com/kumahq/kuma/v3/pkg/test/matchers"
	"github.com/kumahq/kuma/v3/pkg/xds/cache/cla"
	envoy_common "github.com/kumahq/kuma/v3/pkg/xds/envoy"
	envoy_endpoints "github.com/kumahq/kuma/v3/pkg/xds/envoy/endpoints/v3"
)

var _ = Describe("ClusterLoadAssignment CachedRetriever", func() {
	var claCache *cla.CachedRetriever
	var metrics core_metrics.Metrics

	expiration := 2 * time.Second

	BeforeEach(func() {
		var err error
		metrics, err = core_metrics.NewMetrics("Zone")
		Expect(err).ToNot(HaveOccurred())

		claCache, err = cla.NewCache(expiration, metrics)
		Expect(err).ToNot(HaveOccurred())
	})

	It("should cache ClusterLoadAssignment", func() {
		// given
		endpointMap := xds.EndpointMap{
			"backend": []xds.Endpoint{
				{
					Target: "192.168.0.1",
					Port:   uint32(1000),
				},
			},
		}
		cla1, err := claCache.GetCLA(context.Background(), "mesh-0", "", plugins_xds.NewClusterBuilder().WithService("backend").Build(), envoy_common.APIV3, endpointMap)
		Expect(err).ToNot(HaveOccurred())

		cla2, err := claCache.GetCLA(context.Background(), "mesh-0", "", plugins_xds.NewClusterBuilder().WithService("backend").Build(), envoy_common.APIV3, endpointMap)
		Expect(err).ToNot(HaveOccurred())

		Expect(cla1).To(BeIdenticalTo(cla2))
	})

	It("should pick endpoints for proper service", func() {
		// given
		endpointMap := xds.EndpointMap{
			"backend": []xds.Endpoint{
				{
					Target: "192.168.0.1",
					Port:   uint32(1000),
				},
			},
			"web": []xds.Endpoint{
				{
					Target: "192.168.0.2",
					Port:   uint32(1000),
				},
			},
		}

		// when
		clusterBackend := plugins_xds.NewClusterBuilder().WithService("backend").Build()
		claBackend, err := claCache.GetCLA(context.Background(), "mesh-0", "", clusterBackend, envoy_common.APIV3, endpointMap)

		// then
		Expect(err).ToNot(HaveOccurred())
		expectedCla := envoy_endpoints.CreateClusterLoadAssignment("backend", endpointMap["backend"])
		Expect(claBackend).To(matchers.MatchProto(expectedCla))

		// when
		clusterWeb := plugins_xds.NewClusterBuilder().WithService("web").Build()
		claWeb, err := claCache.GetCLA(context.Background(), "mesh-0", "", clusterWeb, envoy_common.APIV3, endpointMap)

		// then
		Expect(err).ToNot(HaveOccurred())
		expectedCla = envoy_endpoints.CreateClusterLoadAssignment("web", endpointMap["web"])
		Expect(claWeb).To(matchers.MatchProto(expectedCla))
	})

	It("should keep the wire form of a cached ClusterLoadAssignment", func() {
		endpointMap := xds.EndpointMap{
			"backend": []xds.Endpoint{{Target: "192.168.0.1", Port: 1000, Tags: map[string]string{"app": "backend"}}},
		}
		cached, err := claCache.GetCLA(context.Background(), "mesh-0", "", plugins_xds.NewClusterBuilder().WithService("backend").Build(), envoy_common.APIV3, endpointMap)
		Expect(err).ToNot(HaveOccurred())

		b, ok := cla.Marshaled(cached)
		Expect(ok).To(BeTrue())
		expected, err := envoy_cache.MarshalResource(cached)
		Expect(err).ToNot(HaveOccurred())
		Expect(b).To(Equal(expected))

		_, ok = cla.Marshaled(proto.Clone(cached))
		Expect(ok).To(BeFalse())
	})
})
