// +kubebuilder:object:generate=true
package tls

import (
	"slices"

	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"

	"github.com/kumahq/kuma/v3/pkg/core/validators"
)

// +kubebuilder:validation:Enum=TLSAuto;TLS10;TLS11;TLS12;TLS13
type TlsVersion string

const (
	TLSVersionAuto TlsVersion = "TLSAuto"
	TLSVersion10   TlsVersion = "TLS10"
	TLSVersion11   TlsVersion = "TLS11"
	TLSVersion12   TlsVersion = "TLS12"
	TLSVersion13   TlsVersion = "TLS13"
)

var TlsVersionOrder = map[TlsVersion]int{
	TLSVersion10: 0,
	TLSVersion11: 1,
	TLSVersion12: 2,
	TLSVersion13: 3,
}

var allTlsVersions = []string{string(TLSVersionAuto), string(TLSVersion10), string(TLSVersion11), string(TLSVersion12), string(TLSVersion13)}

type Version struct {
	// Min defines minimum supported version. One of `TLSAuto`, `TLS10`, `TLS11`, `TLS12`, `TLS13`.
	// +kubebuilder:default=TLSAuto
	Min *TlsVersion `json:"min,omitempty"`
	// Max defines maximum supported version. One of `TLSAuto`, `TLS10`, `TLS11`, `TLS12`, `TLS13`.
	// +kubebuilder:default=TLSAuto
	Max *TlsVersion `json:"max,omitempty"`
}

func ValidateVersion(version *Version) validators.ValidationError {
	var verr validators.ValidationError
	path := validators.Root()
	specificMin := false
	specificMax := false
	if version.Min != nil {
		if !slices.Contains(allTlsVersions, string(*version.Min)) {
			verr.AddErrorAt(path.Field("min"), validators.MakeFieldMustBeOneOfErr("min", allTlsVersions...))
		} else if *version.Min != TLSVersionAuto {
			specificMin = true
		}
	}
	if version.Max != nil {
		if !slices.Contains(allTlsVersions, string(*version.Max)) {
			verr.AddErrorAt(path.Field("max"), validators.MakeFieldMustBeOneOfErr("max", allTlsVersions...))
		} else if *version.Max != TLSVersionAuto {
			specificMax = true
		}
	}

	if specificMin && specificMax && TlsVersionOrder[*version.Min] > TlsVersionOrder[*version.Max] {
		verr.AddViolationAt(path.Field("min"), "min version must be lower than max")
	}

	return verr
}

func ToTlsVersion(version *TlsVersion) tlsv3.TlsParameters_TlsProtocol {
	switch *version {
	case TLSVersion13:
		return tlsv3.TlsParameters_TLSv1_3
	case TLSVersion12:
		return tlsv3.TlsParameters_TLSv1_2
	case TLSVersion11:
		return tlsv3.TlsParameters_TLSv1_1
	case TLSVersion10:
		return tlsv3.TlsParameters_TLSv1_0
	default:
		return tlsv3.TlsParameters_TLS_AUTO
	}
}

func ToUpstreamMaxTlsVersion(version *TlsVersion) tlsv3.TlsParameters_TlsProtocol {
	if version == nil || *version == TLSVersionAuto {
		return tlsv3.TlsParameters_TLSv1_3
	}
	return ToTlsVersion(version)
}

// +kubebuilder:validation:Enum=ECDHE-ECDSA-AES128-GCM-SHA256;ECDHE-ECDSA-AES256-GCM-SHA384;ECDHE-ECDSA-CHACHA20-POLY1305;ECDHE-RSA-AES128-GCM-SHA256;ECDHE-RSA-AES256-GCM-SHA384;ECDHE-RSA-CHACHA20-POLY1305
type TlsCipher string

func (c TlsCipher) String() string { return string(c) }

const (
	EcdheEcdsaAes128GcmSha256  TlsCipher = "ECDHE-ECDSA-AES128-GCM-SHA256"
	EcdheEcdsaAes256GcmSha384  TlsCipher = "ECDHE-ECDSA-AES256-GCM-SHA384"
	EcdheEcdsaChacha20Poly1305 TlsCipher = "ECDHE-ECDSA-CHACHA20-POLY1305"
	EcdheRsaAes128GcmSha256    TlsCipher = "ECDHE-RSA-AES128-GCM-SHA256"
	EcdheRsaAes256GcmSha384    TlsCipher = "ECDHE-RSA-AES256-GCM-SHA384"
	EcdheRsaChacha20Poly1305   TlsCipher = "ECDHE-RSA-CHACHA20-POLY1305"
)

var AllCiphers = []string{
	string(EcdheEcdsaAes128GcmSha256),
	string(EcdheEcdsaAes256GcmSha384),
	string(EcdheEcdsaChacha20Poly1305),
	string(EcdheRsaAes128GcmSha256),
	string(EcdheRsaAes256GcmSha384),
	string(EcdheRsaChacha20Poly1305),
}

// FedRAMPCiphers are the TLS 1.2 cipher suites the FedRAMP cryptography
// baseline allows: ECDHE key exchange with AES-GCM, no ChaCha20-Poly1305 and
// no TLS_RSA_* suites. They are the default for every mesh mTLS connection,
// and a MeshTLS policy can override them. TLS 1.3 negotiates its own suites
// and is unaffected.
var FedRAMPCiphers = []TlsCipher{
	EcdheEcdsaAes128GcmSha256,
	EcdheRsaAes128GcmSha256,
	EcdheEcdsaAes256GcmSha384,
	EcdheRsaAes256GcmSha384,
}

// FedRAMPCipherNames returns FedRAMPCiphers as the strings Envoy expects.
func FedRAMPCipherNames() []string {
	names := make([]string, 0, len(FedRAMPCiphers))
	for _, cipher := range FedRAMPCiphers {
		names = append(names, cipher.String())
	}
	return names
}
