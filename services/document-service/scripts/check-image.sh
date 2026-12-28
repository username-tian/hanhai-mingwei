#!/bin/bash
# Checks a built image the way it is deployed: with no network interface at all and only
# the limits the README names. Needs Docker and the image; removes the containers it starts.
#
#   docker build -t document-service:0.1.0 .
#   IMAGE=document-service:0.1.0 sh scripts/check-image.sh            # about half a minute
#   IMAGE=document-service:0.1.0 BENCH=1 sh scripts/check-image.sh     # also runs the benchmark inside
set -u
cd "$(dirname "$0")/.."
IMG="${IMAGE:-document-service:0.1.0}"
NAME=docsvc-image-check
LIMITS="--network none --memory=2g --pids-limit=512 --cap-drop=ALL --security-opt=no-new-privileges"
# A token for this run only. It never leaves this script and the container's environment.
TOKEN="$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')"
failed=0

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1; }
trap cleanup EXIT
cleanup

wait_healthy() {
  for _ in $(seq 1 60); do
    if docker exec "$1" node -e "fetch('http://127.0.0.1:8790/healthz').then((r) => process.exit(r.ok ? 0 : 1), () => process.exit(1))" 2>/dev/null; then return 0; fi
    sleep 0.5
  done
  echo "FAIL  $1 never answered /healthz. Its log:"; docker logs "$1" 2>&1 | tail -5
  return 1
}
check() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; failed=1; fi; }

echo "image $IMG: $(docker image inspect "$IMG" --format '{{.Size}} bytes, user {{.Config.User}}, entrypoint {{json .Config.Entrypoint}}')" || exit 1

echo "--- with no network interface, and the limits the README names"
docker run -d --name "$NAME" $LIMITS -v "$PWD/scripts:/app/scripts:ro" -e DOCUMENT_SERVICE_TOKEN="$TOKEN" "$IMG" >/dev/null || exit 1
wait_healthy "$NAME"; check $? "answers /healthz with no network at all"
if docker exec "$NAME" node /app/scripts/image-smoke.mjs; then check 0 "health, authentication, compose, every format, document pagination, /stats"; else check 1 "the smoke test (output above)"; fi
docker exec "$NAME" node --input-type=module -e "
import { readdir } from 'node:fs/promises';
const stats = await (await fetch('http://127.0.0.1:8790/stats', { headers: { authorization: 'Bearer ' + process.env.DOCUMENT_SERVICE_TOKEN } })).json();
console.log('      network interfaces: ' + (await readdir('/sys/class/net')).join(' ') + '; browser ' + stats.browser.version);
"
docker stop -t 40 "$NAME" >/dev/null
check "$([ "$(docker inspect "$NAME" --format '{{.State.ExitCode}}')" = 0 ] && echo 0 || echo 1)" "SIGTERM: exit code 0"
docker rm "$NAME" >/dev/null

echo "--- without a token"
docker run --rm --network none "$IMG" >/dev/null 2>&1; check "$([ $? = 2 ] && echo 0 || echo 1)" "exits with code 2 and says why"

echo "--- the browser sandbox switched on where the container does not allow it"
docker run -d --name "$NAME" $LIMITS -e DOCUMENT_SERVICE_TOKEN="$TOKEN" -e CHROMIUM_NO_SANDBOX=0 "$IMG" >/dev/null || exit 1
wait_healthy "$NAME" >/dev/null; check $? "still answers /healthz"
docker exec "$NAME" node --input-type=module -e "
const started = Date.now();
const response = await fetch('http://127.0.0.1:8790/v1/render', { method: 'POST', headers: { authorization: 'Bearer ' + process.env.DOCUMENT_SERVICE_TOKEN, 'content-type': 'application/json' }, body: JSON.stringify({ html: '<html><body><section class=\"page\"><h2>标题</h2><p>正文内容，足够长的一句话。</p></section></body></html>', formats: ['pdf'] }) });
const body = await response.json();
console.log('      ' + response.status + ' ' + body.code + ': ' + body.message + ' — ' + (body.detail && body.detail.reason));
process.exit(response.status === 500 && body.code === 'BROWSER_START' && Date.now() - started < 10000 ? 0 : 1);
"; check $? "a render answers 500 BROWSER_START at once, quoting the browser"

if [ "${BENCH:-0}" = 1 ]; then
  echo "--- the benchmark inside the image"
  docker run --rm $LIMITS -v "$PWD/scripts:/app/scripts:ro" --entrypoint node "$IMG" scripts/bench.mjs --parallel=2
fi

[ "$failed" = 0 ] && echo "image check passed" || echo "image check FAILED"
exit "$failed"
