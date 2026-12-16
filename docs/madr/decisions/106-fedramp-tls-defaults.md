---
title: TLS 1.3 by default and FedRAMP cipher suites for mesh mTLS and Kuma servers
status: accepted
date: 2026-12-16
tags: [tls, mtls, meshtls, fips, fedramp, xds, config]
summary: Mesh mTLS and every Kuma server default to TLS 1.3 and to the FedRAMP TLS 1.2 suite list; no minimum is raised above TLS 1.2 so a rolling upgrade cannot drop a peer, and a `MeshTLS` policy can still require TLS 1.3 or depart from the suite list.
related: [067-meshtls]
---

# TLS 1.3 by default and FedRAMP cipher suites for mesh mTLS and Kuma servers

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

Chosen: TLS 1.3 by default plus the pinned cipher list.

Every mesh mTLS context lists the four ECDHE AES-GCM suites, inbound and outbound, and every outbound one raises its maximum to `TLSv1_3`, where Envoy caps clients at `TLSv1_2` by default; the inbound side already defaults to a TLS 1.3 maximum.
Two default peers therefore always settle on TLS 1.3.
No minimum is raised above `TLSv1_2` on either side, and the zone proxy listeners are left alone as well.
Raising the floor to TLS 1.3 would break traffic during a rolling upgrade: a proxy that has not restarted on this version yet still offers TLS 1.2 as its maximum, so it cannot complete a handshake with a peer that requires TLS 1.3, and zone proxies talk to peers in other zones that upgrade on their own schedule.
An install that needs TLS 1.3 enforced asks for it with `tlsVersion.min: TLS13` in a `MeshTLS` policy, once every proxy runs this version.
Every Kuma server keeps `tlsMinVersion: TLSv1_2` as its default for the same reason, accepts TLS 1.3 whenever the client supports it, and gets the same suite list as its own `tlsCipherSuites` default.
`general.tlsCipherSuites` stays empty on purpose: a non-empty default there would override the per-server list an operator set, so only an explicit `general` value overrides the servers.
An unset `tlsVersion.min`, or `TLSAuto`, keeps Envoy's TLS 1.2 floor, except when the policy caps the maximum below that: the minimum then follows the maximum, so a policy that only sets `tlsVersion.max: TLS12` keeps a valid range.
A `MeshTLS` policy keeps accepting every cipher suite and TLS version it accepted before, so an existing policy keeps validating and keeps its effect: the stricter values are the default, not a restriction.

TLS 1.3 only would not have worked on its own: Envoy documents `cipher_suites` as having no effect when negotiating TLS 1.3, and Go does not let a program choose TLS 1.3 suites, so ChaCha20-Poly1305 stays negotiable in a non-FIPS build either way.
A build whose crypto module is FIPS (`BoringCrypto` Envoy, `GOFIPS140` Go) removes those suites at the library level, and the pinned list covers TLS 1.2 for every other build.

## Consequences

* An existing `MeshTLS` policy that sets `tlsVersion.min` below 1.3, or lists a ChaCha20-Poly1305 suite, keeps working unchanged; it only departs from the FedRAMP baseline where its author asked it to.
* A control plane client that cannot do TLS 1.3 keeps negotiating TLS 1.2, and requiring 1.3 stays an explicit `general.tlsMinVersion: TLSv1_3`.
* A `MeshTLS` policy that sets `tlsVersion.min: TLSAuto` or leaves it unset negotiates TLS 1.3 with any peer that supports it and still accepts TLS 1.2 from one that does not.
* Requiring TLS 1.3 is one policy field (`tlsVersion.min: TLS13`), not a default.
* A peer that never negotiates TLS 1.3 - an unupgraded proxy, or an external scraper on an old TLS stack - keeps working at TLS 1.2 with the FedRAMP suites.
* A policy that negotiates below TLS 1.2 keeps Envoy's default cipher list, because the FedRAMP suites only exist for TLS 1.2 and up.
* `tlsCiphers` only affects connections that negotiate TLS 1.2, because TLS 1.3 suites are fixed by the crypto library.
