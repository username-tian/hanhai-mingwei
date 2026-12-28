# Image of the document service: the service, the Chromium that goes with its
# playwright-core, and Chinese fonts. Everything is installed while the image is
# built. At run time the container needs no network at all, and the browser it
# starts cannot resolve a single host.
#
#   docker build -t document-service:0.1.0 .
#   docker run --rm -p 8790:8790 -e DOCUMENT_SERVICE_TOKEN=<token> document-service:0.1.0
#
# Building needs the three base images and an npm registry. On a network that
# cannot reach them, point the build at mirrors (see README.md):
#   docker build --build-arg NODE_IMAGE=<mirror>/library/node:24-bookworm-slim \
#                --build-arg UBUNTU_IMAGE=<mirror>/library/ubuntu:24.04 \
#                --build-arg NPM_REGISTRY=https://<npm mirror>/ .

# ---- build: TypeScript to JavaScript, then the development dependencies removed -------------
ARG NODE_IMAGE=node:24-bookworm-slim
# Playwright's image for the version of playwright-core in package.json (bump the two together).
ARG PLAYWRIGHT_IMAGE=mcr.microsoft.com/playwright:v1.66.0-noble
# The Chromium build that image carries; the build below fails if it is not there.
ARG CHROMIUM_DIR=chromium-1259
ARG UBUNTU_IMAGE=ubuntu:24.04
ARG NPM_REGISTRY=https://registry.npmjs.org/

# ---- run-time dependencies, by the lock file ---------------------------------------------------
# A stage of its own: the long step further down that installs Chromium's system libraries is
# repeated only when the lock file changes, not whenever the source does.
FROM ${NODE_IMAGE} AS runtime-deps
ARG NPM_REGISTRY
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund --registry="${NPM_REGISTRY}"

# ---- build: TypeScript to JavaScript ------------------------------------------------------------
FROM ${NODE_IMAGE} AS build
ARG NPM_REGISTRY
WORKDIR /app
COPY package.json package-lock.json tsconfig.json tsconfig.build.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund --registry="${NPM_REGISTRY}"
COPY src ./src
RUN npm run build

# ---- chromium: only the one browser is taken out of Playwright's image ------------------------
FROM ${PLAYWRIGHT_IMAGE} AS chromium
ARG CHROMIUM_DIR
# Nothing here runs "playwright install": no browser is downloaded after the base images are pulled.
RUN test -x "/ms-playwright/${CHROMIUM_DIR}/chrome-linux64/chrome"

# ---- runtime ------------------------------------------------------------------------------------
# A plain Ubuntu with Node, that one Chromium, the libraries Chromium needs and Chinese typefaces.
# Playwright's own image carries Firefox and WebKit as well; leaving them out keeps this image under half that size.
FROM ${UBUNTU_IMAGE} AS runtime
ARG CHROMIUM_DIR
# For the package manager of this stage only: nothing may ask a question while the image is built.
ARG DEBIAN_FRONTEND=noninteractive
COPY --from=build /usr/local/bin/node /usr/local/bin/node
COPY --from=runtime-deps /app/node_modules /opt/build/node_modules
COPY --from=chromium /ms-playwright/${CHROMIUM_DIR} /ms-playwright/${CHROMIUM_DIR}
RUN apt-get update \
 # The system libraries of exactly the Chromium version copied above, as Playwright lists them for this distribution.
 && node /opt/build/node_modules/playwright-core/cli.js install-deps chromium \
 # Chinese typefaces the page styles name: Noto Sans CJK SC for text, Noto Serif CJK SC for headings.
 && apt-get install -y --no-install-recommends fonts-noto-cjk libstdc++6 \
 && rm -rf /var/lib/apt/lists/* /opt/build

ENV NODE_ENV=production \
    HOST=0.0.0.0 \
    PORT=8790 \
    TMPDIR=/tmp \
    # Docker's default profile does not let a process create the namespaces Chromium's sandbox
    # is made of, so a plain "docker run" needs the sandbox off. A host that allows them can set
    # this to 0; see README.md. The pages cannot run script either way.
    CHROMIUM_NO_SANDBOX=1

WORKDIR /app
COPY --from=runtime-deps /app/node_modules ./node_modules
COPY --from=build /app/dist ./dist
COPY package.json ./

# The service and the browser run as one unprivileged user; only /tmp is writable.
RUN useradd --system --uid 10001 --home-dir /app app
USER app

# The image is wrong if the service cannot find the browser in it: its own lookup runs here, as the user it runs as.
RUN ["node", "--input-type=module", "-e", "import('./dist/config.js').then((config) => console.log('browser in the image:', config.pickBrowserPath(null)))"]

EXPOSE 8790
# /healthz is the one route that needs no token.
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD ["node", "-e", "fetch('http://127.0.0.1:' + (process.env.PORT || 8790) + '/healthz').then((r) => process.exit(r.ok ? 0 : 1), () => process.exit(1))"]

LABEL org.opencontainers.image.title="document-service" \
      org.opencontainers.image.description="Lays out model-written content and renders it to PPTX, DOCX and PDF with a bundled Chromium. No model calls, no network at run time." \
      org.opencontainers.image.version="0.1.0"

ENTRYPOINT ["node", "dist/index.js"]
