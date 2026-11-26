#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
src="$1"
height="$2"
evict="$3"
bucket="$4"
port="$5"
tag="$6"
width="$7"
dir="work/$tag"
mkdir -p "$dir"
cp -r "$src/include" "$src/src" "$dir"
sed -i -E "s/^#define BLOCK_SIZE .*/#define BLOCK_SIZE $width/; s/^#define HEIGHT .*/#define HEIGHT $height/; s/^#define BUCKET_SIZE .*/#define BUCKET_SIZE $bucket/; s/^#define EVICT_RATE .*/#define EVICT_RATE $evict/; s/^#define SERVER_PORT .*/#define SERVER_PORT $port/; /#include <boost\/progress.hpp>/d" "$dir/include/config.h"
sed -i -E '/boost::progress_display|\+\+show_progress/d' "$dir/src/DuetORAM.cpp"
sed -i '/memset(bucket\[0\],0,sizeof(TYPE_DATA)\*BUCKET_SIZE);/c\        for (int word = 0; word < DATA_CHUNKS; ++word) memset(bucket[word], 0, sizeof(TYPE_DATA)*BUCKET_SIZE);' "$dir/src/DuetORAM.cpp"
sed -i -e "s@tcp://\*:@tcp://127.0.0.1:@g" -e "s@tcp://localhost@tcp://127.0.0.1@g" "$dir"/src/*.cpp "$dir/include/config.h"
sed -i '/bucket\[0\]\[ii\] = blockIDs\[iter\];/a\            for (int word = 1; word < DATA_CHUNKS; ++word)\n                bucket[word][ii] = blockIDs[iter] ^ (static_cast<TYPE_DATA>(word) * 0x9e3779b97f4a7c15ULL);' "$dir/src/DuetORAM.cpp"
sed -i '/assert(recoveredBlock\[0\] == blockID/a\    for (int word = 1; word < DATA_CHUNKS; ++word)\n        assert(recoveredBlock[word] == (blockID ^ (static_cast<TYPE_DATA>(word) * 0x9e3779b97f4a7c15ULL)));' "$dir/src/ClientDuetORAM.cpp"
sed -i -e "/pthread_setaffinity_np/d" -e "/void\* ServerDuetORAM::thread_loadRetrievalData_func/,/^}/s/^}/    return nullptr;\n}/" "$dir/src/ServerDuetORAM.cpp"
# Use the verified EMP/OpenSSL AES implementation.
sed -i "s/if (CPUFeatures::has_aesni())/if (false)/g" "$dir/src/ServerDuetORAM.cpp"
g++ -std=gnu++17 -include cstdint -g -O0 -march=native -maes -mpclmul -pthread -fopenmp -I "$dir/include" -I deps -I emp "$dir"/src/*.cpp emp/emp-tool/emp-tool.cpp -o "$dir/main" -l:libzmq.so.5 -lssl -lcrypto >"$dir/build.log" 2>&1
