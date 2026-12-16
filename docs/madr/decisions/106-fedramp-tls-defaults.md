---
title: FedRAMP cipher suites for mesh mTLS and Kuma servers
status: accepted
date: 2026-12-16
tags: [tls, mtls, meshtls, fips, fedramp, xds, config]
summary: Mesh mTLS and every Kuma server default to the FedRAMP TLS 1.2 suite list; TLS 1.3 was already the negotiated default, no minimum moves above TLS 1.2 so a rolling upgrade cannot drop a peer, and TLS 1.3 suites stay with the crypto module.
related: [067-meshtls]
---

# FedRAMP cipher suites for mesh mTLS and Kuma servers

* Status: accepted
* Date: 2026-12-16

## Context and Problem Statement

A FedRAMP cryptography scan of the mesh repositories found two gaps in the TLS configuration the mesh generates and serves:

* mesh mTLS let Envoy pick the TLS version and the TLS 1.2 cipher suites, so a connection could negotiate ChaCha20-Poly1305, which is not FIPS approved and not part of the FedRAMP cipher list;
* the Kuma servers defaulted to `tlsMinVersion: TLSv1_2` with no cipher list, so the Go servers could also pick ChaCha20-Poly1305.

The cipher list the FedRAMP baseline asks for is TLS 1.2 ECDHE with AES-GCM (no ChaCha20-Poly1305, no `TLS_RSA_*`), with TLS 1.3 allowed.

## Considered Options

* Keep the current defaults and rely on a `MeshTLS` policy and per-server config in the FedRAMP deployment.
* Raise the minimum to TLS 1.3.
* Default mesh mTLS and the servers to TLS 1.3, keep TLS 1.2 as the floor, and pin the TLS 1.2 cipher list.

## Decision Outcome

Chosen: the pinned cipher list, with the version range left alone.

Every mesh mTLS context lists the four ECDHE AES-GCM suites: the inbound listener, the outbound connection, the zone proxy listeners and the route backend clusters.
The data plane admin listener the control plane dials over mTLS for readiness lists them too, as do the workload identity readiness listener and the merged-metrics mTLS listener.
TLS 1.3 is already what two default data plane proxies negotiate, because the `MeshTLS` plugin has raised the outbound maximum to TLS 1.3 since 3.0 and Envoy's server maximum is TLS 1.3 by default; this decision does not change the version range.
No minimum is raised above `TLSv1_2`, so a rolling upgrade cannot drop a peer: a proxy that has not restarted on this version yet still caps itself at TLS 1.2, and it negotiates TLS 1.2 with the new suite list, because Envoy's default client list already offers all four of those suites.
Requiring TLS 1.3 stays a policy field (`tlsVersion.min: TLS13`), set once every proxy runs a version that offers TLS 1.3.
Every Kuma server keeps `tlsMinVersion: TLSv1_2` and its own `tlsCipherSuites` default is the same suite list, so the list applies to the TLS 1.2 connections those servers accept.
That includes the Kubernetes admission webhook server, which is built through `controller-runtime` and until now served Go's defaults; `general.tlsMinVersion`, `general.tlsMaxVersion` and `general.tlsCipherSuites` reach it the same way they reach the other servers.
`general.tlsCipherSuites` stays empty on purpose: a non-empty default there would override the per-server list an operator set, so only an explicit `general` value overrides the servers.
An unset `tlsVersion.min`, or `TLSAuto`, keeps Envoy's TLS 1.2 floor, except when the policy caps the maximum below that: the minimum then follows the maximum, so a policy that only sets `tlsVersion.max: TLS11` keeps a valid range.
A `MeshTLS` policy keeps accepting every cipher suite and TLS version it accepted before, and it keeps its effect; the suite list only applies where nothing is configured.
Only the serving side needs the list: a client that offers more suites still negotiates one of the four, so the KDS, MADS and inter-CP clients keep their Go or Envoy defaults and the server decides the suite.

A policy that lists only suites outside the FedRAMP list narrows the connection to them, and the peer's listener now accepts only the FedRAMP list, so a policy that lists the two ChaCha20-Poly1305 suites and nothing else no longer reaches a default peer when the connection negotiates TLS 1.2, which is the case when the policy caps itself at TLS 1.2 or the peer is older than 3.0, the release that moved the outbound maximum to TLS 1.3.
A policy scoped to the destination only sets the receiving side, so the connecting side keeps whatever its own matching policy says, and the two lists have to intersect.
The alternative, leaving the listener on Envoy's default list, would keep that policy working and leave ChaCha20-Poly1305 negotiable on TLS 1.2, which is the gap the FedRAMP scan reports.

TLS 1.3 only would not have worked on its own: Envoy documents `cipher_suites` as having no effect when negotiating TLS 1.3, and Go does not let a program choose TLS 1.3 suites, so ChaCha20-Poly1305 stays negotiable in a non-FIPS build either way.
A build whose crypto module is FIPS (`BoringCrypto` Envoy, `GOFIPS140` Go) removes those suites at the library level, and the pinned list covers TLS 1.2 for every other build.

## Consequences

* An existing `MeshTLS` policy that lists a ChaCha20-Poly1305 suite next to a FedRAMP suite keeps working; one that lists only suites outside the list has to add a FedRAMP suite to reach a peer with no `tlsCiphers`.
* A control plane client that cannot do TLS 1.3 keeps negotiating TLS 1.2, and requiring 1.3 stays an explicit `general.tlsMinVersion: TLSv1_3`.
* A `MeshTLS` policy that sets `tlsVersion.min: TLSAuto` or leaves it unset negotiates TLS 1.3 with any peer that supports it and still accepts TLS 1.2 from one that does not.
* Requiring TLS 1.3 is one policy field (`tlsVersion.min: TLS13`), not a default.
* A FIPS crypto module is what removes ChaCha20-Poly1305 from TLS 1.3, because neither Envoy nor Go lets a program choose TLS 1.3 suites.
* A peer that never negotiates TLS 1.3 - an unupgraded proxy, or an external scraper on an old TLS stack - keeps working at TLS 1.2 with the FedRAMP suites.
* A policy that negotiates below TLS 1.2 and leaves `tlsCiphers` unset keeps Envoy's default cipher list, because the FedRAMP suites only exist for TLS 1.2 and up.
* `tlsCiphers` only affects connections that negotiate TLS 1.2, because TLS 1.3 suites are fixed by the crypto library.
