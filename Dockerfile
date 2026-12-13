# One image: the Go server plus the pinned Archipelago and its venv, which run the rooms.
# Needs the submodule checked out first: make archipelago, or git submodule update --init.

# Debian: TinyGo's arm64 binary needs glibc.
ARG GO_IMAGE=golang:1.27.4-trixie
ARG PYTHON_IMAGE=python:3.13-alpine3.23

FROM ${GO_IMAGE} AS go
# Same version as the Makefile's.
COPY --from=tinygo/tinygo:0.45.0 /usr/local/tinygo /usr/local/tinygo
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go tool templ generate \
	&& CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/ilots-manager ./cmd/server \
	&& mkdir -p /out/modules \
	&& for dir in modules/*/; do \
		[ "$dir" = modules/sdk/ ] && continue; \
		(cd "$dir" && /usr/local/tinygo/bin/tinygo build -target=wasip1 -buildmode=c-shared -no-debug -o "/out/modules/$(basename "$dir").wasm" .) || exit 1; \
	done

FROM ${PYTHON_IMAGE} AS python
COPY --from=ghcr.io/astral-sh/uv:0.13.13 /uv /usr/local/bin/uv
# Kivy has no musl wheels: SDL2 headers to build it from source.
RUN apk add --no-cache build-base cmake git pkgconf mesa-dev \
	sdl2-dev sdl2_image-dev sdl2_mixer-dev sdl2_ttf-dev
WORKDIR /opt/archipelago
COPY third_party/archipelago/ ./
# Same install as make archipelago, then the check MultiServer would otherwise run at each start.
# setuptools is for cythonize.
RUN uv venv --python /usr/local/bin/python /opt/venv \
	&& uv pip install --no-cache --python /opt/venv/bin/python pip "setuptools>=75,<81" \
		-r requirements.txt $(for f in worlds/*/requirements.txt; do printf -- '-r %s ' "$f"; done) \
	&& /opt/venv/bin/python -W ignore -c 'import ModuleUpdate; ModuleUpdate.update()' </dev/null \
	&& /opt/venv/bin/cythonize -b -i _speedups.pyx \
	&& rm -rf build _speedups.c

FROM ${PYTHON_IMAGE}
RUN apk add --no-cache libstdc++ tini \
	&& adduser -D -H -u 1000 ilots \
	&& install -d -o ilots -g ilots /data
COPY --from=python /opt/venv /opt/venv
# Writable, as in make dev: Archipelago writes host.yaml and logs next to itself, and its home-directory fallback breaks.
COPY --from=python --chown=ilots:ilots /opt/archipelago /opt/archipelago
COPY --from=go /out/ /opt/ilots/
# The requirements check passed at build time; skip repeating it at every room start.
ENV SKIP_REQUIREMENTS_UPDATE=1 \
	ILOTS_PATHS_DATA=/data \
	ILOTS_PATHS_MODULES=/opt/ilots/modules \
	ILOTS_PATHS_ARCHIPELAGO=/opt/archipelago \
	ILOTS_PATHS_PYTHON=/opt/venv/bin/python
USER ilots
WORKDIR /data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/sbin/tini", "--", "/opt/ilots/ilots-manager"]
CMD ["serve"]
