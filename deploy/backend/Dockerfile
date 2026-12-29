FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
ENV GOTOOLCHAIN=local CGO_ENABLED=0
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ .
RUN go build -mod=readonly -trimpath -buildvcs=false -o /out/gsc-server ./cmd/server

FROM alpine@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
WORKDIR /app
RUN addgroup -S -g 10001 gsc && adduser -S -D -u 10001 -G gsc gsc \
    && mkdir -p /app/pb_data && chown gsc:gsc /app/pb_data
COPY --from=build --chmod=0555 /out/gsc-server /usr/local/bin/gsc-server
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/gsc-server"]
CMD ["serve", "--http=0.0.0.0:8090", "--dir=/app/pb_data"]
