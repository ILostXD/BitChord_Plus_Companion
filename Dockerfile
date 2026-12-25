FROM golang:1.26.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bitchord-plus-companion .

FROM python:3.12-slim-bookworm AS taglib-build
RUN apt-get update && apt-get install -y --no-install-recommends g++ libtag1-dev nlohmann-json3-dev && rm -rf /var/lib/apt/lists/*
COPY ops/taglib.cpp /src/taglib.cpp
RUN g++ -std=c++17 -O2 -Wall -Wextra /src/taglib.cpp -ltag -o /glaze-taglib

FROM python:3.12-slim-bookworm AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends libtag1v5 libchromaprint-tools && rm -rf /var/lib/apt/lists/* \
    && pip install --no-cache-dir streamrip==2.1.0 && useradd -u 10001 -m companion && mkdir /state && chown companion:companion /state
COPY --from=build /out/bitchord-plus-companion /usr/local/bin/bitchord-plus-companion
COPY --from=taglib-build /glaze-taglib /usr/local/bin/glaze-taglib
COPY qobuz_config.py /usr/local/lib/glaze/qobuz_config.py
USER companion
EXPOSE 8080
ENTRYPOINT ["bitchord-plus-companion"]

FROM node:24-bookworm-slim AS deemix-node
FROM ghcr.io/bambanah/deemix@sha256:aff6120619685b339a704b49bec13469684dbec2c7e39cd7bdf0014217dd1d0a AS deemix-upstream

FROM runtime AS with-deemix
USER root
COPY --from=deemix-node /usr/local/bin/node /usr/local/bin/node
COPY --from=deemix-upstream /app/packages/cli/dist/main.cjs /usr/local/lib/deemix/main.cjs
RUN printf '#!/bin/sh\nexec /usr/local/bin/node /usr/local/lib/deemix/main.cjs "$@"\n' > /usr/local/bin/deemix \
    && chmod 755 /usr/local/bin/deemix && deemix --version
USER companion

FROM runtime AS standard
