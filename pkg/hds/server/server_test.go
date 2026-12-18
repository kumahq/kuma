package server_test

import (
	"context"
	"io"
	"time"

	envoy_core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_service_health "github.com/envoyproxy/go-control-plane/envoy/service/health/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	envoy_cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc"

	hds_server "github.com/kumahq/kuma/v3/pkg/hds/server"
	v3 "github.com/kumahq/kuma/v3/pkg/hds/v3"
	util_proto "github.com/kumahq/kuma/v3/pkg/util/proto"
	util_xds_v3 "github.com/kumahq/kuma/v3/pkg/util/xds/v3"
)

type nodeIDHasher struct{}

func (nodeIDHasher) ID(node *envoy_core.Node) string {
	return node.GetId()
}

type mockStream struct {
	grpc.ServerStream
	ctx    context.Context
	recvCh chan *envoy_service_health.HealthCheckRequestOrEndpointHealthResponse
	sentCh chan *envoy_service_health.HealthCheckSpecifier
}

func (s *mockStream) Context() context.Context {
	return s.ctx
}

func (s *mockStream) Send(hcs *envoy_service_health.HealthCheckSpecifier) error {
	s.sentCh <- hcs
	return nil
}

func (s *mockStream) Recv() (*envoy_service_health.HealthCheckRequestOrEndpointHealthResponse, error) {
	req, more := <-s.recvCh
	if !more {
		return nil, io.EOF
	}
	return req, nil
}

var _ = Describe("HDS server", func() {
	It("should send the health check specifier from the snapshot", func() {
		// given
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		node := &envoy_core.Node{Id: "default.dp-1"}
		cache := envoy_cache.NewSnapshotCache(false, nodeIDHasher{}, nil)
		hcs := &envoy_service_health.HealthCheckSpecifier{
			Interval: util_proto.Duration(5 * time.Second),
		}
		snapshot := util_xds_v3.NewSingleTypeSnapshot("v1", v3.HealthCheckSpecifierType, []types.Resource{hcs})
		Expect(cache.SetSnapshot(ctx, node.Id, snapshot)).To(Succeed())

		stream := &mockStream{
			ctx:    ctx,
			recvCh: make(chan *envoy_service_health.HealthCheckRequestOrEndpointHealthResponse, 1),
			sentCh: make(chan *envoy_service_health.HealthCheckSpecifier, 1),
		}
		srv := hds_server.New(ctx, cache, nil)
		errCh := make(chan error, 1)
		go func() {
			errCh <- srv.StreamHealthCheck(stream)
		}()

		// when
		stream.recvCh <- &envoy_service_health.HealthCheckRequestOrEndpointHealthResponse{
			RequestType: &envoy_service_health.HealthCheckRequestOrEndpointHealthResponse_HealthCheckRequest{
				HealthCheckRequest: &envoy_service_health.HealthCheckRequest{Node: node},
			},
		}

		// then
		var sent *envoy_service_health.HealthCheckSpecifier
		Eventually(stream.sentCh).Should(Receive(&sent))
		Expect(sent.GetInterval().AsDuration()).To(Equal(5 * time.Second))
		Consistently(stream.sentCh, "200ms").ShouldNot(Receive())

		// when
		updated := &envoy_service_health.HealthCheckSpecifier{
			Interval: util_proto.Duration(10 * time.Second),
		}
		snapshot = util_xds_v3.NewSingleTypeSnapshot("v2", v3.HealthCheckSpecifierType, []types.Resource{updated})
		Expect(cache.SetSnapshot(ctx, node.Id, snapshot)).To(Succeed())

		// then
		Eventually(stream.sentCh).Should(Receive(&sent))
		Expect(sent.GetInterval().AsDuration()).To(Equal(10 * time.Second))

		close(stream.recvCh)
		Eventually(errCh).Should(Receive(BeNil()))
	})
})
