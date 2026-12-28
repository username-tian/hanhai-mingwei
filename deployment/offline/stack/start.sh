#!/usr/bin/env bash
# 瀚海明微 离线一键启动：生成配置 → 载入镜像 → compose 启动（全新空数据）→ 健康检查。
# 服务器不需要联网。重复运行是安全的：已载入的镜像和已生成的 .env 都会沿用。
set -euo pipefail

STACK_DIR=${STACK_DIR:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)}
IMAGES_DIR=${IMAGES_DIR:-$(cd -- "$STACK_DIR/.." && pwd)/images}
PROJECT=${PROJECT_NAME:-hanhai-mingwei}
cd "$STACK_DIR"

say() { echo "[start] $*"; }
gen() { head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'; }

# 1. 配置
if [ ! -f .env ]; then
  [ -f .env.example ] || { echo "缺少 .env.example" >&2; exit 1; }
  : > .env
  while IFS= read -r line || [ -n "$line" ]; do
    if [[ "$line" == *__GENERATE__* ]]; then line=${line//__GENERATE__/$(gen)}; fi
    printf '%s\n' "$line" >> .env
  done < .env.example
  chmod 600 .env
  say "已生成 .env（随机口令）。管理员初始密码：grep DEFAULT_SUPERUSER_PASSWORD .env"
fi
if grep -q '__GENERATE__' .env; then echo ".env 仍有 __GENERATE__ 占位，请先填写" >&2; exit 1; fi
for k in MYSQL_PASSWORD MINIO_PASSWORD ELASTIC_PASSWORD REDIS_PASSWORD CLICKHOUSE_PASSWORD \
         DOCUMENT_SERVICE_TOKEN DEFAULT_SUPERUSER_PASSWORD; do
  grep -q "^$k=." .env || { echo ".env 缺少 $k" >&2; exit 1; }
done
for f in private.pem public.pem; do
  [ -s "secrets/$f" ] || { echo "缺少 secrets/$f（登录口令解密密钥对，只读挂载进容器）" >&2; exit 1; }
done
command -v docker >/dev/null 2>&1 || { echo "未安装 docker" >&2; exit 1; }
if docker compose version >/dev/null 2>&1; then
  DC=(docker compose)
elif command -v docker-compose >/dev/null 2>&1; then
  DC=(docker-compose)
else
  echo "需要 Docker Compose v2（docker compose）" >&2; exit 1
fi

# 2. 载入镜像
[ -f "$IMAGES_DIR/images.txt" ] || { echo "找不到 $IMAGES_DIR/images.txt" >&2; exit 1; }
while IFS=$'\t' read -r tar ref _id; do
  [ -n "$tar" ] || continue
  if docker image inspect "$ref" >/dev/null 2>&1; then say "镜像已存在 $ref"; continue; fi
  say "载入 images/$tar"
  docker load -i "$IMAGES_DIR/$tar"
done < "$IMAGES_DIR/images.txt"

# 3. 启动并等待全部健康
export COMPOSE_PROJECT_NAME="$PROJECT"
if ! "${DC[@]}" up -d --wait --wait-timeout "${WAIT_TIMEOUT:-600}"; then
  "${DC[@]}" ps
  echo "--- app 最近日志 ---"
  "${DC[@]}" logs --tail=60 app || true
  exit 1
fi
"${DC[@]}" ps

# 4. 健康检查
PORT=$(grep -m1 '^SVR_WEB_HTTP_PORT=' .env | cut -d= -f2)
PORT=${PORT:-19228}
curl -fsS -m 10 "http://127.0.0.1:$PORT/api/v1/system/healthz" >/dev/null && say "healthz OK"
say "访问入口：http://<服务器IP>:$PORT    管理员初始密码见 .env 的 DEFAULT_SUPERUSER_PASSWORD"
