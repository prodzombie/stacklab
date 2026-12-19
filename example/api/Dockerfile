FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY go.mod *.go ./
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -o /api .

FROM postgres:16-alpine
COPY --from=builder /api /api
USER postgres
ENTRYPOINT ["/api"]
