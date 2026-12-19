FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY go.mod *.go ./
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -o /worker .

FROM alpine:3.21
COPY --from=builder /worker /worker
USER nobody
CMD ["/worker"]
