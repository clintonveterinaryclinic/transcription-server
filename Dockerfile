# Always runs on the processor of this computer, Go can build for other ones
FROM    --platform=$BUILDPLATFORM golang:1.27.4-alpine3.24 AS build
WORKDIR /build
COPY    .   .

# Install bash and protoc
RUN     apk add --no-cache bash protoc protobuf-dev

ARG     GO_MODULE=github.com/clintonveterinaryclinic/transcription-server
ENV     GO_MODULE=${GO_MODULE}

# Install golang plugins and transpile protobuf to go
RUN     ./.devcontainer/install-proto-plugins.sh && \
        ./local-dev/apply-proto-go.sh

# Compile project
ARG     VERSION=dev
ARG     TARGETARCH
RUN     CGO_ENABLED=0 GOARCH=${TARGETARCH} go build \
            -ldflags "-X ${GO_MODULE}/src/grpc/version.version=${VERSION}" \
            -o /app .

# Only the file, for make build
FROM    scratch AS binary
COPY    --from=build /app /transcription-server

# Actual image
FROM    alpine:3.24
COPY    --from=build /app /app
ENTRYPOINT [ "/app" ]
