# Stage 1: preprocess — produce refs.bin from references.json.gz
FROM golang:1.22 AS prep
WORKDIR /app
COPY . .
RUN mkdir -p /out && \
    go run ./cmd/preprocess \
      -in resources/references.json.gz -out /out/refs.bin

# Stage 2: build static API binary
FROM golang:1.22 AS build
WORKDIR /app
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w" -o /out/api ./cmd/api

# Final: minimal distroless image
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/api /api
COPY --from=prep  /out/refs.bin /data/refs.bin
EXPOSE 8080
ENTRYPOINT ["/api"]
