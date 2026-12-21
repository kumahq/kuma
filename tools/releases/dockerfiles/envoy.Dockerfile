ARG DOCKERHUB_LIBRARY=
FROM ${DOCKERHUB_LIBRARY}debian:13.8@sha256:db311a288aef4e4e0a3c2c1de9a948150774c7a16ac449fc117c899faff8902c AS envoy
ARG ARCH

COPY /build/artifacts-linux-$ARCH/envoy/envoy /envoy
