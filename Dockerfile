# syntax=docker/dockerfile:1

FROM golang:1.25-bookworm AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
	-o /out/job-center ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=builder /out/job-center /usr/local/bin/job-center
COPY configs/config.example.yaml /etc/job-center/config.yaml

USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/job-center"]
CMD ["-config", "/etc/job-center/config.yaml"]
