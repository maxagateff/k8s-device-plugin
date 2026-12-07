# Copyright (c) 2019-2022, NVIDIA CORPORATION.  All rights reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.


ARG GO_BASE_IMAGE=golang:1.27.4
ARG SHELL_BASE_IMAGE=busybox:1.37.0-musl
ARG RUNTIME_BASE_IMAGE=nvcr.io/nvidia/distroless/go:v4.2.2

# Base build environment.
FROM ${GO_BASE_IMAGE} AS base

# Development environment.
FROM base AS devel

WORKDIR /work
COPY * .

ARG GOPROXY="https://proxy.golang.org,direct"
ENV GOPROXY=${GOPROXY}

RUN make install-tools

RUN git config --file=/.gitconfig --add safe.directory /work

# Build device plugin applications.
FROM base AS build

WORKDIR /build
COPY . .

RUN mkdir /artifacts

ARG VERSION="N/A"
ARG GIT_COMMIT="unknown"

RUN make PREFIX=/artifacts cmds

# Build BusyBox utilities.
FROM ${SHELL_BASE_IMAGE} AS shell

RUN mkdir /busybox \
 && cp /bin/busybox /busybox/busybox \
 && /busybox/busybox --install -s /busybox

COPY hack/check-busybox-prefer-applets.sh /tmp/check-busybox-prefer-applets.sh

RUN /tmp/check-busybox-prefer-applets.sh /busybox/busybox

# Final runtime image.
FROM ${RUNTIME_BASE_IMAGE} AS application

ARG RUNTIME_BASE_IMAGE

USER 0:0

COPY --from=shell /busybox /busybox

RUN ["/busybox/ln", "-s", "/busybox/sh", "/bin/sh"]

ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/busybox

# NVML and CDI socket path compatibility.
RUN rm -r /var/run && ln -s /run /var/run

ENV NVIDIA_DISABLE_REQUIRE="true"
ENV NVIDIA_VISIBLE_DEVICES=all
ENV NVIDIA_DRIVER_CAPABILITIES=compute,utility

ARG VERSION="N/A"
ARG GIT_COMMIT="unknown"
ARG BUILD_TIMESTAMP
ARG IMAGE_SOURCE="https://github.com/maxagateff/k8s-device-plugin"

LABEL org.opencontainers.image.title="Kubernetes GPU Device Plugin"
LABEL org.opencontainers.image.description="GPU device plugin for Kubernetes"
LABEL org.opencontainers.image.source="${IMAGE_SOURCE}"
LABEL org.opencontainers.image.url="${IMAGE_SOURCE}"
LABEL org.opencontainers.image.documentation="${IMAGE_SOURCE}"
LABEL org.opencontainers.image.revision="${GIT_COMMIT}"
LABEL org.opencontainers.image.version="${VERSION}"
LABEL org.opencontainers.image.created="${BUILD_TIMESTAMP}"
LABEL org.opencontainers.image.base.name="${RUNTIME_BASE_IMAGE}"
LABEL org.opencontainers.image.licenses="Apache-2.0"

COPY LICENSE /licenses/

COPY --from=build /artifacts/config-manager         /usr/bin/config-manager
COPY --from=build /artifacts/gpu-feature-discovery  /usr/bin/gpu-feature-discovery
COPY --from=build /artifacts/mps-control-daemon     /usr/bin/mps-control-daemon
COPY --from=build /artifacts/nvidia-device-plugin   /usr/bin/nvidia-device-plugin

ENTRYPOINT ["nvidia-device-plugin"]
