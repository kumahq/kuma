package auth_test

import (
	"context"
	"encoding/json"

	envoy_core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_sd "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	envoy_server "github.com/envoyproxy/go-control-plane/pkg/server/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pkg/errors"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/structpb"

	mesh_proto "github.com/kumahq/kuma/v3/api/mesh/v1alpha1"
	core_mesh "github.com/kumahq/kuma/v3/pkg/core/resources/apis/mesh"
	core_manager "github.com/kumahq/kuma/v3/pkg/core/resources/manager"
	core_model "github.com/kumahq/kuma/v3/pkg/core/resources/model"
	"github.com/kumahq/kuma/v3/pkg/core/resources/model/rest"
	core_store "github.com/kumahq/kuma/v3/pkg/core/resources/store"
	"github.com/kumahq/kuma/v3/pkg/plugins/resources/memory"
	test_model "github.com/kumahq/kuma/v3/pkg/test/resources/model"
	v3 "github.com/kumahq/kuma/v3/pkg/util/xds/v3"
	"github.com/kumahq/kuma/v3/pkg/xds/auth"
)

type testAuthenticator struct {
	callCounter int
}

var _ auth.Authenticator = &testAuthenticator{}

func (t *testAuthenticator) Authenticate(_ context.Context, resource core_model.Resource, credential auth.Credential) (auth.Binding, error) {
	if _, ok := resource.(*core_mesh.DataplaneResource); !ok {
		return auth.Binding{}, errors.Errorf("no matching authenticator for %s resource", resource.Descriptor().Name)
	}

	t.callCounter++
	if credential == "pass" {
		return auth.Binding{Labels: mesh_proto.MultiValueTagSet{"kuma.io/workload": {"web": true}}}, nil
	}
	return auth.Binding{}, errors.New("invalid credential")
}

var _ = Describe("Auth Callbacks", func() {
	var testAuth *testAuthenticator
	var resManager core_manager.ResourceManager
	var callbacks envoy_server.Callbacks

	dpRes := &core_mesh.DataplaneResource{
		Meta: &test_model.ResourceMeta{
			Name: "web-01",
			Mesh: "default",
		},
		Spec: &mesh_proto.Dataplane{
			Networking: &mesh_proto.Dataplane_Networking{
				Address: "127.0.0.1",
				Inbound: []*mesh_proto.Dataplane_Networking_Inbound{
					{
						Port:        8080,
						ServicePort: 8081,
						Protocol:    "http",
					},
				},
			},
		},
	}

	BeforeEach(func() {
		memStore := memory.NewStore()
		resManager = core_manager.NewResourceManager(memStore)
		testAuth = &testAuthenticator{}
		callbacks = v3.AdaptDeltaCallbacks(auth.NewCallbacks(resManager, testAuth, auth.DPNotFoundRetry{}))

		err := resManager.Create(context.Background(), core_mesh.NewMeshResource(), core_store.CreateByKey(core_model.DefaultMesh, core_model.NoMesh))
		Expect(err).ToNot(HaveOccurred())
		err = resManager.Create(context.Background(), dpRes, core_store.CreateByKey("web-01", "default"))
		Expect(err).ToNot(HaveOccurred())
	})

	It("should successfully authenticate", func() {
		// given
		ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "pass"}))
		streamID := int64(1)

		// when
		err := callbacks.OnDeltaStreamOpen(ctx, streamID, "")

		// then
		Expect(err).ToNot(HaveOccurred())

		// when
		err = callbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{
				Id: "default.web-01",
			},
		})

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(testAuth.callCounter).To(Equal(1))
	})

	It("should keep the binding with the stream it authenticated", func() {
		// given
		authCallbacks := auth.NewCallbacks(resManager, testAuth, auth.DPNotFoundRetry{})
		deltaCallbacks := v3.AdaptDeltaCallbacks(authCallbacks)
		ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "pass"}))
		Expect(deltaCallbacks.OnDeltaStreamOpen(ctx, 1, "")).To(Succeed())
		Expect(deltaCallbacks.OnDeltaStreamOpen(ctx, 2, "")).To(Succeed())

		// when only stream 1 authenticates
		Expect(deltaCallbacks.OnStreamDeltaRequest(context.Background(), 1, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{Id: "default.web-01"},
		})).To(Succeed())

		// then
		binding, ok := authCallbacks.Binding(1)
		Expect(ok).To(BeTrue())
		Expect(binding).To(Equal(auth.Binding{Labels: mesh_proto.MultiValueTagSet{"kuma.io/workload": {"web": true}}}))
		_, ok = authCallbacks.Binding(2)
		Expect(ok).To(BeFalse())

		// when the stream closes, its binding goes with it
		deltaCallbacks.OnDeltaStreamClosed(context.Background(), 1, &envoy_core.Node{})
		_, ok = authCallbacks.Binding(1)
		Expect(ok).To(BeFalse())
	})

	It("should authenticate when DP is passed through Envoy metadata", func() {
		// given mesh without web-01 dataplane
		ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "pass"}))
		streamID := int64(1)
		err := resManager.Delete(context.Background(), core_mesh.NewDataplaneResource(), core_store.DeleteByKey("web-01", "default"))
		Expect(err).ToNot(HaveOccurred())

		// when
		err = callbacks.OnDeltaStreamOpen(ctx, streamID, "")

		// then
		Expect(err).ToNot(HaveOccurred())

		// when
		res := rest.From.Resource(dpRes)
		jsonRes, err := json.Marshal(res)
		Expect(err).ToNot(HaveOccurred())
		err = callbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{
				Id: "default.web-01",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"dataplane.resource": {
							Kind: &structpb.Value_StringValue{
								StringValue: string(jsonRes),
							},
						},
					},
				},
			},
		})

		// then
		Expect(err).ToNot(HaveOccurred())
	})

	It("should not let change node id once it's authenticated", func() {
		// given
		ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "pass"}))
		streamID := int64(1)

		// when
		err := callbacks.OnDeltaStreamOpen(ctx, streamID, "")

		// then
		Expect(err).ToNot(HaveOccurred())

		// when
		err = callbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{
				Id: "default.web-01",
			},
		})

		// then
		Expect(err).ToNot(HaveOccurred())

		// when
		err = callbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{
				Id: "default.web-02",
			},
		})

		// then
		Expect(err).To(MatchError("stream was authenticated for ID default.web-01. Received request is for node with ID default.web-02. Node ID cannot be changed after stream is initialized"))
	})

	It("should accept delta requests that omit Node after the first request", func() {
		// given
		deltaCallbacks := v3.AdaptDeltaCallbacks(auth.NewCallbacks(resManager, testAuth, auth.DPNotFoundRetry{}))
		ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "pass"}))
		streamID := int64(1)

		// when
		err := deltaCallbacks.OnDeltaStreamOpen(ctx, streamID, "")

		// then
		Expect(err).ToNot(HaveOccurred())

		// when first delta request carries Node
		err = deltaCallbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{
				Id: "default.web-01",
			},
		})

		// then
		Expect(err).ToNot(HaveOccurred())

		// when subsequent delta request omits Node (per xDS spec)
		err = deltaCallbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{})

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(testAuth.callCounter).To(Equal(1)) // auth must not be called again when Node is absent
	})

	It("should not authenticate when DP is absent in the CP and it's not passed through Envoy metadata", func() {
		// given
		ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "pass"}))
		streamID := int64(1)

		// when
		err := callbacks.OnDeltaStreamOpen(ctx, streamID, "")

		// then
		Expect(err).ToNot(HaveOccurred())

		// when
		err = callbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{
				Id: "default.web-02",
			},
		})

		// then
		Expect(err.Error()).To(ContainSubstring("not found"))
	})

	It("should throw an error on authentication fail", func() {
		// given
		ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "invalid"}))
		streamID := int64(1)

		// when
		err := callbacks.OnDeltaStreamOpen(ctx, streamID, "")

		// then
		Expect(err).ToNot(HaveOccurred())

		// when
		err = callbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
			Node: &envoy_core.Node{
				Id: "default.web-01",
			},
		})

		// then
		Expect(err).To(MatchError("authentication failed: invalid credential"))
	})

	DescribeTable("should reject proxy types other than dataplane",
		func(proxyType string) {
			// given
			ctx := metadata.NewIncomingContext(context.Background(), metadata.New(map[string]string{"authorization": "pass"}))
			streamID := int64(1)

			// when
			err := callbacks.OnDeltaStreamOpen(ctx, streamID, "")

			// then
			Expect(err).ToNot(HaveOccurred())

			// when
			err = callbacks.OnStreamDeltaRequest(context.Background(), streamID, &envoy_sd.DeltaDiscoveryRequest{
				Node: &envoy_core.Node{
					Id: "default.web-01",
					Metadata: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"dataplane.proxyType": {
								Kind: &structpb.Value_StringValue{
									StringValue: proxyType,
								},
							},
						},
					},
				},
			})

			// then
			Expect(err).To(MatchError(ContainSubstring("unsupported proxy type %q", proxyType)))
		},
		Entry("ingress", "ingress"),
		Entry("egress", "egress"),
	)
})
