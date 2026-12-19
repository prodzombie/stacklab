FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY go.mod *.go ./
RUN CGO_ENABLED=0 go build -o /api .

FROM postgres:16-alpine
COPY --from=builder /api /api
USER postgres
ENTRYPOINT ["/api"]
