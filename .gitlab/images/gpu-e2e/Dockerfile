ARG HELM_BASE_IMAGE=nexus.agm.rest/images/alpine/helm:3.22.1
ARG REGCTL_BASE_IMAGE=nexus.agm.rest/images/regclient/regctl:v0.11.7-alpine

FROM ${REGCTL_BASE_IMAGE} AS regctl

FROM ${HELM_BASE_IMAGE}

USER root

ARG KUBECTL_VERSION=v1.37.2

COPY --from=regctl /usr/local/bin/regctl /usr/local/bin/regctl

RUN set -eux; \
    apk add --no-cache \
        bash \
        jq \
        curl \
        make \
        git \
        ca-certificates; \
    curl -fsSL \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl" \
        -o /tmp/kubectl; \
    curl -fsSL \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl.sha256" \
        -o /tmp/kubectl.sha256; \
    cd /tmp; \
    echo "$(cat kubectl.sha256)  kubectl" | sha256sum -c -; \
    install -m 0755 kubectl /usr/local/bin/kubectl; \
    rm -f kubectl kubectl.sha256; \
    addgroup -g 10001 e2e; \
    adduser -D -u 10001 -G e2e -h /home/e2e -s /bin/bash e2e

ENV HOME=/home/e2e

WORKDIR /home/e2e

USER 10001:10001

RUN set -eux; \
    test "$(id -u)" -eq 10001; \
    helm version --short; \
    kubectl version --client; \
    regctl version; \
    bash --version; \
    jq --version

ENTRYPOINT []