# Build stage: compiles a fully static binary so the final image needs no libc.
FROM golang:1.26-alpine AS build

WORKDIR /src

# Dependencies are their own layer, so editing source does not re-download them.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# CGO off plus a trimmed path makes the binary portable and reproducible. -s -w drops
# the symbol table and DWARF data, which is most of the size.
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

# Runtime stage: distroless static has no shell and no package manager, so there is
# very little to exploit if the process is ever compromised.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/api /api

# Provided by the base image; the process never runs as root.
USER nonroot:nonroot

EXPOSE 8080

ENTRYPOINT ["/api"]
