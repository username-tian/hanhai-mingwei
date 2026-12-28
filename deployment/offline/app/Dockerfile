# 瀚海明微 offline app image.
#
# This assembles the production-stage layout of the repo Dockerfile from the
# artifacts that the live WSL deployment at 19228 actually runs (bin/ built by
# `bash build.sh --go` on 2026-12-24, deployed web-dist, repo conf), instead of
# rebuilding the Go/npm toolchain inside the image. No account credentials are
# baked in: all secrets arrive at run time through environment variables
# rendered into conf/service_conf.yaml by entrypoint.sh.
#
# Build (from build/build-package.sh):
#   docker build -f app/Dockerfile -t hanhai-mingwei/offline:20261225 app/
ARG BASE_IMAGE=ubuntu:24.04
FROM ${BASE_IMAGE}

ARG DEBIAN_FRONTEND=noninteractive

# nginx serves the SPA and reverse-proxies /api/v1 -> 9380, /api/v1/admin -> 9381
# (same layout as the repo production stage). curl for healthchecks; ca-certificates
# for outbound model-provider TLS; fontconfig + Noto CJK for gopdf rendering.
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl nginx fontconfig fonts-dejavu-core \
 && rm -rf /var/lib/apt/lists/* \
 && fc-cache -f \
 && rm -f /etc/nginx/sites-enabled/default

WORKDIR /hanhai-mingwei

# Compiled backend binaries: the exact artifacts the live stack runs.
COPY bin/hanhai_mingwei_server bin/hanhai_mingwei_server
COPY bin/hanhai-mingwei-gateway bin/hanhai-mingwei-gateway
RUN chmod 755 bin/hanhai_mingwei_server bin/hanhai-mingwei-gateway

# Runtime resources.
COPY resources/deepdoc internal/rag/res/deepdoc/
COPY resources/tiktoken/cl100k_base.tiktoken deps/cl100k_base.tiktoken
COPY resources/huggingface.co deps/huggingface.co/
COPY resources/fonts/NotoSansCJKsc-VF.ttf /usr/local/share/fonts/truetype/noto/NotoSansCJKsc-VF.ttf
COPY agent/templates agent/templates
COPY knowledge_compile_templates internal/ingestion/knowledge_compile/templates

# Configuration: rendered from the template by entrypoint.sh with env vars.
COPY conf conf
COPY conf/service_conf.yaml.template conf/service_conf.yaml.template
COPY VERSION VERSION

# Frontend + nginx.
COPY web-dist web/dist
COPY nginx/nginx.conf nginx/proxy.conf /etc/nginx/
COPY nginx/hanhai-mingwei.conf /etc/nginx/conf.d/
RUN mkdir -p /etc/nginx/conf.d /var/log/nginx /hanhai-mingwei/logs
COPY entrypoint.sh entrypoint.sh
RUN chmod 755 entrypoint.sh

ENV HF_ENDPOINT=https://hf-mirror.com

EXPOSE 80 9380 9381
ENTRYPOINT ["./entrypoint.sh"]
