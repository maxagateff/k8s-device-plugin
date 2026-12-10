ARG GO_BASE_IMAGE
ARG SONAR_BASE_IMAGE

FROM ${GO_BASE_IMAGE} AS golang

FROM ${SONAR_BASE_IMAGE}

COPY --from=golang /usr/local/go /usr/local/go

ENV GOROOT=/usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}"