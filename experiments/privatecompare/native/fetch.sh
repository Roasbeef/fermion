#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
base=https://zenodo.org/api/records/20568623/files
curl -fsSL --max-time 45 "$base/Offline-Online%20Version.zip/content" -o 'Offline-Online Version.zip'
curl -fsSL --max-time 45 "$base/Pure-Online%20Version.zip/content" -o 'Pure-Online Version.zip'
sha256sum -c <<'SUMS'
52c7adef298959c9cb65feaff0c6ab4b07599e60e18973282369491773286bc0  Offline-Online Version.zip
5c9a817a29cdc67d6ecbaef7494fe5359a0670417c33689c3cf860db38baa32e  Pure-Online Version.zip
SUMS
unzip -qo 'Offline-Online Version.zip'
unzip -qo 'Pure-Online Version.zip'
git clone --depth 1 --branch 0.2.5 https://github.com/emp-toolkit/emp-tool.git emp
test "$(git -C emp rev-parse HEAD)" = 636b07de93027901705d4d7c2a263add882c2ce6
mkdir -p deps
curl -fsSL --max-time 45 https://raw.githubusercontent.com/zeromq/cppzmq/v4.10.0/zmq.hpp -o deps/zmq.hpp
curl -fsSL --max-time 45 https://raw.githubusercontent.com/zeromq/libzmq/v4.3.5/include/zmq.h -o deps/zmq.h

sha256sum -c <<'SUMS'
1f8b641161dcf12641ae4951c2c49552de425be88d66c988ec5e85046f1320f6  deps/zmq.hpp
af28f65648ab8fbf3c000bdf6395776249fc5d98d28c720f4350c61fb2d91b1a  deps/zmq.h
SUMS
