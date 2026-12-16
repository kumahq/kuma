---
title: TLS 1.3 minimum and FedRAMP cipher suites for mesh mTLS and Kuma servers
status: accepted
date: 2026-12-16
tags: [tls, mtls, meshtls, fips, fedramp, xds, config]
summary: Mesh mTLS and every Kuma server default to TLS 1.3 and to the FedRAMP TLS 1.2 suite list; `MeshTLS` keeps TLS 1.2 as the lowest allowed minimum and drops the ChaCha20-Poly1305 suites, because TLS 1.3 suites cannot be restricted through Envoy or Go.
related: [067-meshtls]
---

# TLS 1.3 minimum and FedRAMP cipher suites for mesh mTLS and Kuma servers

* Status: accepted
* Date: 2026-12-16

## Context and Problem Statement

A FedRAMP cryptography scan of the mesh repositories found two gaps in the TLS configuration the mesh generates and serves:

* mesh mTLS let Envoy pick the TLS version and the TLS 1.2 cipher suites, so a connection could negotiate ChaCha20-Poly1305, which is not FIPS approved and not part of the FedRAMP cipher list;
* the Kuma servers defaulted to `tlsMinVersion: TLSv1_2` with no cipher list, so the Go servers could also pick ChaCha20-Poly1305.

The cipher list the FedRAMP baseline asks for is TLS 1.2 ECDHE with AES-GCM (no ChaCha20-Poly1305, no `TLS_RSA_*`), with TLS 1.3 allowed.

## Considered Options

* Keep the current defaults and rely on a `MeshTLS` policy and per-server config in the FedRAMP deployment.
* Raise the minimum to TLS 1.3 only.
* Default mesh mTLS and the servers to TLS 1.3, keep TLS 1.2 as a floor a policy can lower to, and pin the TLS 1.2 cipher list.

## Decision Outcome

Chosen: TLS 1.3 minimum plus the pinned cipher list as the default.

Inbound mesh mTLS listeners built by the `MeshTLS` plugin and the zone proxy listener pin `TLSv1_3` as the minimum and list the four ECDHE AES-GCM suites; their maximum is Envoy's server default, which is already TLS 1.3.
Outbound mesh mTLS contexts, from `MeshTLS` and from the route backend clusters, list the same suites with `TLSv1_3` as the maximum and keep `TLSv1_2` as the minimum, so a peer whose policy caps it lower stays reachable.
The serving side is what enforces the floor, so an outbound context never has to know the peer's policy.
Pinning TLS 1.3 there cannot break an upgrade, because both ends of mesh mTLS are Envoy proxies distributed by Kuma, and every Envoy Kuma has shipped supports TLS 1.3; an external peer such as Prometheus scraping a meshmetric listener uses a modern Go TLS stack.
Every Kuma server keeps `tlsMinVersion: TLSv1_2` as its default, so a control plane client that cannot negotiate TLS 1.3 keeps connecting, and each server's own `tlsCipherSuites` default is the same suite list.
`general.tlsCipherSuites` stays empty on purpose: a non-empty default there would override the per-server list an operator set, so only an explicit `general` value overrides the servers.
An unset `tlsVersion.min`, or `TLSAuto`, resolves to TLS 1.3 on the inbound side rather than leaving the version to Envoy, except when the policy caps the maximum below that: the default minimum then follows the maximum, so a policy that only sets `tlsVersion.max: TLS12` keeps a valid range.
A `MeshTLS` policy keeps accepting every cipher suite and TLS version it accepted before, so an existing policy keeps validating and keeps its effect: the stricter values are the default, not a restriction.

TLS 1.3 only would not have worked on its own: Envoy documents `cipher_suites` as having no effect when negotiating TLS 1.3, and Go does not let a program choose TLS 1.3 suites, so ChaCha20-Poly1305 stays negotiable in a non-FIPS build either way.
A build whose crypto module is FIPS (`BoringCrypto` Envoy, `GOFIPS140` Go) removes those suites at the library level, and the pinned list covers TLS 1.2 for every other build.

## Consequences

* An existing `MeshTLS` policy that sets `tlsVersion.min` below 1.3, or lists a ChaCha20-Poly1305 suite, keeps working unchanged; it only departs from the FedRAMP baseline where its author asked it to.
* A control plane client that cannot do TLS 1.3 keeps negotiating TLS 1.2, and requiring 1.3 stays an explicit `general.tlsMinVersion: TLSv1_3`.
* A `MeshTLS` policy that sets `tlsVersion.min: TLSAuto` or leaves it unset now serves only TLS 1.3, and sets `tlsVersion.min: TLS12` to step back.
* A policy that caps its own outbound maximum below TLS 1.3 cannot reach a peer that serves only TLS 1.3.
* A policy that negotiates below TLS 1.2 keeps Envoy's default cipher list, because the FedRAMP suites only exist for TLS 1.2 and up.
* `tlsCiphers` only affects connections that negotiate TLS 1.2, because TLS 1.3 suites are fixed by the crypto library.
