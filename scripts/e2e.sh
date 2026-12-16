#!/usr/bin/env bash
# Browser tests of the web interface (web/e2e/, Playwright and axe) against a running
# Compose stack on the simulator's errand scenario, its user signed up and its Volvo ID
# connected: task compose-test runs them on its own stack; task e2e on task compose-sim.
#
#   scripts/e2e.sh <compose network>     # PLAYWRIGHT_IMAGE: the pinned Playwright image
#
# The browsers come from the Playwright image. The test code and its runner come from
# web/node_modules, mounted read only: @playwright/test and @axe-core/playwright are
# plain JavaScript. Even on macOS and arm64 the host's install runs as is in the Linux
# container, at the versions of package-lock.json, with nothing to install. The runner
# refuses browsers of another version than its own: web/package.json pins
# @playwright/test to the image's version.
# Screenshots, and the report of a failed run, go to web/e2e-results/ (ignored by git).
set -euo pipefail
cd "$(dirname "$0")/.."

network=${1:?usage: scripts/e2e.sh <compose network>}
: "${PLAYWRIGHT_IMAGE:?set PLAYWRIGHT_IMAGE (the Taskfile does)}"
[ -x web/node_modules/.bin/playwright ] || { echo "e2e: run task web-install first" >&2; exit 1; }

# Chromium upgrades http://web:8082 to HTTPS. Share the web container's network
# namespace so the browser can use loopback for the stack's plain HTTP server.
web=$(docker ps --filter "network=$network" --filter label=com.docker.compose.service=web --quiet)
[[ -n "$web" && "$web" != *$'\n'* ]] || { echo "e2e: expected one web container on $network" >&2; exit 1; }

# The mount point of the writable results, inside the read-only web/.
rm -rf web/e2e-results
mkdir -p web/e2e-results

# As the host user, so that the results stay the host's; HOME for the browsers' profile.
docker run --rm --init --ipc=host --network "container:$web" \
	--user "$(id -u):$(id -g)" -e HOME=/tmp -e CI="${CI:-}" \
	-e RUNSTEN_E2E_URL=http://127.0.0.1:8082 \
	-v "$PWD/web:/web:ro" -v "$PWD/web/e2e-results:/web/e2e-results" -w /web \
	"$PLAYWRIGHT_IMAGE" node_modules/.bin/playwright test
