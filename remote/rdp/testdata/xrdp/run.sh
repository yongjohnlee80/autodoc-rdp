#!/bin/sh
# Runs the client's tests against a real xrdp, in a container that it starts and removes. Arguments go to go test.
set -eu
cd "$(dirname "$0")"
name="autodoc-rdp-xrdp-$$"
docker build -q -t autodoc-rdp-xrdp . >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT INT TERM
docker run -d --rm --name "$name" --shm-size=256m -p 127.0.0.1::3389 autodoc-rdp-xrdp >/dev/null
RDP_TEST_CONTAINER=$name RDP_TEST_ADDR=$(docker port "$name" 3389 | head -n 1) go test -C ../.. -tags xrdp -count=1 -run XRDP "$@" .
