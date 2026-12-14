package envoy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	net_url "net/url"
	"os"
	"strings"
	"time"

	envoy_bootstrap_v3 "github.com/envoyproxy/go-control-plane/envoy/config/bootstrap/v3"
	"github.com/pkg/errors"
	"github.com/sethvargo/go-retry"

	kuma_dp "github.com/kumahq/kuma/v3/pkg/config/app/kuma-dp"
	"github.com/kumahq/kuma/v3/pkg/core"
	core_xds "github.com/kumahq/kuma/v3/pkg/core/xds"
	util_proto "github.com/kumahq/kuma/v3/pkg/util/proto"
	kuma_version "github.com/kumahq/kuma/v3/pkg/version"
	"github.com/kumahq/kuma/v3/pkg/xds/bootstrap/types"
)

type remoteBootstrapClient struct {
	operatingSystem string
}

func NewRemoteBootstrapClient(operatingSystem string) BootstrapClient {
	return &remoteBootstrapClient{operatingSystem: operatingSystem}
}

var (
	log           = core.Log.WithName("dataplane")
	DpNotFoundErr = errors.New("Dataplane entity not found. If you are running on Universal please create a Dataplane entity on kuma-cp before starting kuma-dp or pass it to kuma-dp run --dataplane-file=/file. If you are running on Kubernetes, please check the kuma-cp logs to determine why the Dataplane entity could not be created by the automatic sidecar injection.")
)

func InvalidRequestErr(msg string) error {
	return errors.Errorf("Invalid request: %s", msg)
}

func IsInvalidRequestErr(err error) bool {
	return strings.HasPrefix(err.Error(), "Invalid request: ")
}

func (b *remoteBootstrapClient) Fetch(ctx context.Context, opts Opts, metadata map[string]string, otelEnv *core_xds.OtelBootstrapInventory, features []string) (*envoy_bootstrap_v3.Bootstrap, *types.KumaSidecarConfiguration, error) {
	bootstrapUrl, err := net_url.Parse(opts.Config.ControlPlane.URL)
	if err != nil {
		return nil, nil, err
	}
	if bootstrapUrl.Scheme != "http" && bootstrapUrl.Scheme != "https" {
		return nil, nil, errors.Errorf("unsupported URL scheme %q, must be http or https", bootstrapUrl.Scheme)
	}
	client := &http.Client{Timeout: time.Second * 10}

	if bootstrapUrl.Scheme == "https" {
		tlsConfig := &tls.Config{
			MinVersion: tls.VersionTLS12,
		}
		client.Transport = &http.Transport{
			TLSClientConfig: tlsConfig,
		}
		switch {
		case opts.Config.ControlPlane.TlsSkipVerify:
			log.Info("[WARNING] --skip-verify is set, the Control Plane certificate will not be verified")
			tlsConfig.InsecureSkipVerify = true // #nosec G402 -- opt-in via --skip-verify
		case opts.Config.ControlPlane.CaCert != "":
			certPool := x509.NewCertPool()
			if ok := certPool.AppendCertsFromPEM([]byte(opts.Config.ControlPlane.CaCert)); !ok {
				return nil, nil, errors.New("could not add certificate")
			}
			tlsConfig.RootCAs = certPool
		}
	}

	retryCtx, cancel := context.WithTimeout(ctx, opts.Config.ControlPlane.Retry.MaxDuration.Duration)
	defer cancel()
	var respBytes []byte
	// The request uses ctx, not retryCtx, so the deadline never cuts off an
	// attempt and the last error stays the real reason, such as DpNotFoundErr.
	err = retry.Do(retryCtx, retry.NewConstant(opts.Config.ControlPlane.Retry.Backoff.Duration), func(context.Context) error {
		log.Info("trying to fetch bootstrap configuration from the Control Plane", "features", features)
		bootstrapUrl.Path = "/bootstrap"
		respBytes, err = b.requestForBootstrap(ctx, client, bootstrapUrl, opts, metadata, otelEnv, features)
		if err == nil {
			return nil
		}
		if IsInvalidRequestErr(err) { // there is no point in retrying invalid request
			return err
		}

		switch err {
		case DpNotFoundErr:
			log.Info("Dataplane entity is not yet found in the Control Plane. If you are running on Kubernetes, the control plane is most likely still in the process of converting Pod to Dataplane. If it takes too long, check pod events and control plane logs to see possible cause. Retrying.", "backoff", opts.Config.ControlPlane.Retry.Backoff)
		default:
			log.Info("could not fetch bootstrap configuration, make sure you are not trying to connect to global-cp. retrying (this could help only if you're connecting to zone-cp).", "backoff", opts.Config.ControlPlane.Retry.Backoff, "err", err.Error())
		}
		return retry.RetryableError(err)
	})
	if err != nil {
		return nil, nil, err
	}

	bootstrap := &types.BootstrapResponse{}
	if err := json.Unmarshal(respBytes, bootstrap); err != nil {
		return nil, nil, err
	}

	envoyBootstrap := &envoy_bootstrap_v3.Bootstrap{}
	if err := util_proto.FromYAML(bootstrap.Bootstrap, envoyBootstrap); err != nil {
		return nil, nil, err
	}
	return envoyBootstrap, &bootstrap.KumaSidecarConfiguration, nil
}

func (b *remoteBootstrapClient) resourceMetadata(cfg kuma_dp.DataplaneResources) types.ProxyResources {
	var maxMemory uint64

	if cfg.MaxMemoryBytes == 0 {
		maxMemory = DetectMaxMemory()
	} else {
		maxMemory = cfg.MaxMemoryBytes
	}

	res := types.ProxyResources{}

	if maxMemory != 0 {
		res.MaxHeapSizeBytes = maxMemory
	}

	return res
}

func (b *remoteBootstrapClient) requestForBootstrap(ctx context.Context, client *http.Client, url *net_url.URL, opts Opts, metadata map[string]string, otelEnv *core_xds.OtelBootstrapInventory, features []string) ([]byte, error) {
	var dataplaneResource string
	if opts.Dataplane != nil {
		dpJSON, err := json.Marshal(opts.Dataplane)
		if err != nil {
			return nil, err
		}
		dataplaneResource = string(dpJSON)
	}
	token := ""
	if opts.Config.DataplaneRuntime.TokenPath != "" {
		tokenData, err := os.ReadFile(opts.Config.DataplaneRuntime.TokenPath)
		if err != nil {
			return nil, err
		}
		token = string(tokenData)
	}
	if opts.Config.DataplaneRuntime.Token != "" {
		token = opts.Config.DataplaneRuntime.Token
	}
	// Remove any trailing and starting spaces.
	token = strings.TrimSpace(token)

	resources := b.resourceMetadata(opts.Config.DataplaneRuntime.Resources)

	envoyVersion, err := GetEnvoyVersion(opts.Config.DataplaneRuntime.BinaryPath)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get Envoy version")
	}

	if envoyVersion.KumaDpCompatible, err = VersionCompatible(kuma_version.Envoy, envoyVersion.Version); err != nil {
		runLog.Error(err, "cannot determine envoy version compatibility")
	} else if !envoyVersion.KumaDpCompatible {
		runLog.Info("Envoy version incompatible", "expected", kuma_version.Envoy, "current", envoyVersion.Version)
	} else {
		runLog.Info("fetched Envoy version", "version", envoyVersion)
	}

	request := types.BootstrapRequest{
		Mesh:               opts.Config.Dataplane.Mesh,
		Name:               opts.Config.Dataplane.Name,
		ProxyType:          opts.Config.Dataplane.ProxyType,
		DataplaneToken:     token,
		DataplaneTokenPath: opts.Config.DataplaneRuntime.TokenPath,
		DataplaneResource:  dataplaneResource,
		CaCert:             opts.Config.ControlPlane.CaCert,
		Version: types.Version{
			KumaDp: types.KumaDpVersion{
				Version:   kuma_version.Build.Version,
				GitTag:    kuma_version.Build.GitTag,
				GitCommit: kuma_version.Build.GitCommit,
				BuildDate: kuma_version.Build.BuildDate,
			},
			Envoy: types.EnvoyVersion{
				Version:          envoyVersion.Version,
				Build:            envoyVersion.Build,
				KumaDpCompatible: envoyVersion.KumaDpCompatible,
			},
		},
		DynamicMetadata: metadata,
		OtelEnv:         otelEnv,
		DNSPort:         opts.Config.DNS.ProxyPort,
		ReadinessPort:   opts.Config.Dataplane.ReadinessPort,
		// AppProbeProxyEnabled controls whether the per-pod HTTP probe proxy is enabled.
		//
		// IMPORTANT: The BootstrapRequest JSON tag for this field is intentionally
		// "appProbeProxyDisabled".
		//
		// This DP request mirrors the CP contract. Since v2.9.0 the JSON wire key for
		// this setting has been "appProbeProxyDisabled". Both CP and DP rely on this
		// shape. Renaming the field to AppProbeProxyDisabled or changing the tag to
		// "appProbeProxyEnabled" will cause behavior inversions with mixed versions.
		//
		// Upgrade pitfalls if changed:
		//   - New DP -> Old CP:
		//       Old CP reads "appProbeProxyDisabled: true" into
		//       AppProbeProxyEnabled = true, which treats the proxy as enabled.
		//   - Old DP -> New CP:
		//       Old DP still sends the "disabled" wire key. A new CP expecting a
		//       different field/tag will flip the meaning.
		//
		// These flips can break probes and traffic during rolling upgrades. We avoid
		// that by keeping this exact JSON tag and the current semantics.
		//
		// DO NOT rename, DO NOT change the JSON tag, and DO NOT invert the meaning.
		//
		// Context: https://github.com/kumahq/kuma/issues/13885
		AppProbeProxyEnabled: opts.Config.ApplicationProbeProxyServer.Port > 0,
		OperatingSystem:      b.operatingSystem,
		Features:             features,
		Resources:            resources,
		Workdir:              opts.Config.DataplaneRuntime.WorkDir,
		MetricsResources: types.MetricsResources{
			CertPath: opts.Config.DataplaneRuntime.Metrics.CertPath,
			KeyPath:  opts.Config.DataplaneRuntime.Metrics.KeyPath,
		},
		SystemCaPath:     opts.Config.DataplaneRuntime.SystemCaPath,
		TransparentProxy: opts.Config.DataplaneRuntime.TransparentProxy,
		IPv6Enabled:      opts.Config.DataplaneRuntime.IPv6Enabled,
		SpireResources: types.SpireResources{
			SocketPath: opts.Config.DataplaneRuntime.Spire.SocketPath,
		},
	}
	jsonBytes, err := json.MarshalIndent(request, "", " ")
	if err != nil {
		return nil, errors.Wrap(err, "could not marshal request to json")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url.String(), bytes.NewReader(jsonBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("accept", "application/json")
	req.Header.Set("content-type", "application/json")
	resp, err := client.Do(req) // #nosec G704 -- scheme validated to http/https above
	if err != nil {
		return nil, errors.Wrap(err, "request to bootstrap server failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, errors.Wrapf(err, "Unable to read the response with status code: %d. Make sure you are using https URL", resp.StatusCode)
		}
		if resp.StatusCode == http.StatusNotFound && len(bodyBytes) == 0 {
			return nil, DpNotFoundErr
		}
		if resp.StatusCode == http.StatusNotFound && string(bodyBytes) == "404: Page Not Found" { // response body of Go HTTP Server when hit for invalid endpoint
			return nil, errors.New("There is no /bootstrap endpoint for provided CP address. Double check if the address passed to the CP has a DP Server port (5678 by default), not HTTP API (5681 by default)")
		}
		if resp.StatusCode/100 == 4 {
			return nil, InvalidRequestErr(string(bodyBytes))
		}
		return nil, errors.Errorf("unexpected status code: %d", resp.StatusCode)
	}
	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, errors.Wrap(err, "could not read the body of the response")
	}
	return respBytes, nil
}
