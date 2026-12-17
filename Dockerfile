# syntax=docker/dockerfile:1

# Stage 1: Build static Go binary for cmd/api
FROM golang:1.25-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/upi-reconciler ./cmd/api

# Stage 2: Minimal non-root runtime image
FROM gcr.io/distroless/static-debian12:nonroot

ENV ADDR=:8080
EXPOSE 8080

COPY --from=builder /out/upi-reconciler /upi-reconciler

ENTRYPOINT ["/upi-reconciler"]
