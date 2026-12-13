# Browser assets (Node only at build time)
FROM node:24-alpine AS assets
WORKDIR /src
COPY package.json package-lock.json* ./
RUN npm ci || npm install
COPY . .
RUN npx vite build

# The Go binary
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go tool templ generate && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app .

# Runtime: the binary and the built assets, plus busybox (debug image) so one-off commands run over SSH:
# railway ssh -- /srv/app <command> (the SSH session needs /bin/sh)
FROM gcr.io/distroless/static-debian12:debug-nonroot
USER root
RUN ["/busybox/sh", "-c", "mkdir -p /bin && ln -s /busybox/sh /bin/sh"]
USER nonroot
WORKDIR /srv
COPY --from=build /out/app /srv/app
COPY --from=assets /src/public /srv/public
ENV APP_ENV=production PORT=3000
EXPOSE 3000
ENTRYPOINT ["/srv/app"]
CMD ["serve", "--migrate"]
