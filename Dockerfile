# Build the interface, then the program, then ship only the program.
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/agos ./cmd/agos && mkdir /out/data

FROM scratch
COPY --from=build /out/agos /agos
# The login and settings live here; keep it on a volume. The folder belongs to
# the user the program runs as, so a new volume starts out writable.
COPY --from=build --chown=65532:65532 /out/data /data
VOLUME /data
ENV AGOS_DATA=/data AGOS_LISTEN=0.0.0.0:8177
EXPOSE 8177
USER 65532:65532
ENTRYPOINT ["/agos"]
