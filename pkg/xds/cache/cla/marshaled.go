package cla

import (
	"runtime"
	"sync"
	"weak"

	envoy_endpoint "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	envoy_types "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	envoy_cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
)

// A cached CLA is shared by every proxy of the mesh and never modified, so its
// wire form is computed once instead of once per proxy at snapshot versioning.
var marshaledCLAs sync.Map // weak.Pointer[envoy_endpoint.ClusterLoadAssignment] -> []byte

func storeMarshaled(r envoy_types.Resource) error {
	cla, ok := r.(*envoy_endpoint.ClusterLoadAssignment)
	if !ok {
		return nil
	}
	b, err := envoy_cache.MarshalResource(cla)
	if err != nil {
		return err
	}
	key := weak.Make(cla)
	marshaledCLAs.Store(key, b)
	runtime.AddCleanup(cla, func(k weak.Pointer[envoy_endpoint.ClusterLoadAssignment]) {
		marshaledCLAs.Delete(k)
	}, key)
	return nil
}

// Marshaled returns the deterministic wire form of a CLA handed out by the
// cache, as envoy_cache.MarshalResource would produce it.
func Marshaled(r envoy_types.Resource) ([]byte, bool) {
	cla, ok := r.(*envoy_endpoint.ClusterLoadAssignment)
	if !ok {
		return nil, false
	}
	b, ok := marshaledCLAs.Load(weak.Make(cla))
	if !ok {
		return nil, false
	}
	return b.([]byte), true
}
