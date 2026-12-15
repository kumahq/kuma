package utils_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/kumahq/kuma/v2/test/framework/utils"
)

var _ = Describe("DockerHubImage", func() {
	DescribeTable("without a mirror",
		func(image string) {
			GinkgoT().Setenv("DOCKERHUB_MIRROR", "")

			Expect(utils.DockerHubImage(image)).To(Equal(image))
		},
		Entry("official image", "debian:13.8"),
		Entry("namespaced image", "rancher/k3s:v1.37.0-k3s1"),
		Entry("image with the docker.io registry", "docker.io/smallstep/step-cli:0.30.2"),
		Entry("other registry", "ghcr.io/spiffe/spire-server:1.16.0"),
	)

	DescribeTable("with a mirror",
		func(image, expected string) {
			GinkgoT().Setenv("DOCKERHUB_MIRROR", "mirror.example.com/dockerhub/")

			Expect(utils.DockerHubImage(image)).To(Equal(expected))
		},
		Entry("official image", "debian:13.8", "mirror.example.com/dockerhub/library/debian:13.8"),
		Entry("official image pinned by digest", "postgres:latest@sha256:4ea9", "mirror.example.com/dockerhub/library/postgres:latest@sha256:4ea9"),
		Entry("namespaced image", "rancher/k3s:v1.37.0-k3s1", "mirror.example.com/dockerhub/rancher/k3s:v1.37.0-k3s1"),
		Entry("namespaced image with the docker.io registry", "docker.io/smallstep/step-cli:0.30.2", "mirror.example.com/dockerhub/smallstep/step-cli:0.30.2"),
		Entry("official image with the docker.io registry", "docker.io/debian:13.8", "mirror.example.com/dockerhub/library/debian:13.8"),
		Entry("other registry", "ghcr.io/spiffe/spire-server:1.16.0", "ghcr.io/spiffe/spire-server:1.16.0"),
		Entry("registry with a port", "localhost:5000/kuma-cp:dev", "localhost:5000/kuma-cp:dev"),
	)

	It("accepts a mirror without a trailing slash", func() {
		GinkgoT().Setenv("DOCKERHUB_MIRROR", "mirror.example.com/dockerhub")

		Expect(utils.DockerHubImage("debian:13.8")).To(Equal("mirror.example.com/dockerhub/library/debian:13.8"))
	})
})
