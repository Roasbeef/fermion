// BIP158 SipHash-2-4 microbenchmark for equal-length, 34-byte scripts on x86.
// Build with g++ -std=c++17 -O3 -mavx2 siphash-batch.cc -o siphash-batch.
#include <algorithm>
#include <array>
#include <chrono>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <random>
#include <vector>

using Word = std::uint64_t;
using Four = Word __attribute__((vector_size(32)));
using Script = std::array<unsigned char, 34>;

template <int N, class T> inline T rot(T x) {
    return (x << N) | (x >> (64 - N));
}

template <class T> inline void round24(T& a, T& b, T& c, T& d) {
    a += b; b = rot<13>(b) ^ a; a = rot<32>(a);
    c += d; d = rot<16>(d) ^ c;
    a += d; d = rot<21>(d) ^ a;
    c += b; b = rot<17>(b) ^ c; c = rot<32>(c);
}

// GCC broadcasts scalar constants in operations on a vector.
template <class T, class Load> inline T hash34(T k0, T k1, Load load) {
    T a = k0 ^ UINT64_C(0x736f6d6570736575);
    T b = k1 ^ UINT64_C(0x646f72616e646f6d);
    T c = k0 ^ UINT64_C(0x6c7967656e657261);
    T d = k1 ^ UINT64_C(0x7465646279746573);
    for (int word = 0; word < 5; ++word) {
        T m = load(word);
        d ^= m;
        round24(a, b, c, d);
        round24(a, b, c, d);
        a ^= m;
    }
    c ^= 255;
    for (int i = 0; i < 4; ++i) round24(a, b, c, d);
    return a ^ b ^ c ^ d;
}

inline Word load_word(const Script& s, int word) {
    Word value = 0;
    if (word == 4) {
        std::memcpy(&value, s.data() + 32, 2);
        return value | (Word(s.size()) << 56);
    }
    std::memcpy(&value, s.data() + 8 * word, 8);
    return value;
}

using Kernel = void(const Script*, std::size_t, Word, Word, Word*);

__attribute__((noipa))
void scalar(const Script* scripts, std::size_t n, Word k0, Word k1, Word* out) {
    for (std::size_t i = 0; i < n; ++i) {
        out[i] = hash34(k0, k1, [&](int w) { return load_word(scripts[i], w); });
    }
}

__attribute__((noipa))
void avx2(const Script* scripts, std::size_t n, Word k0, Word k1, Word* out) {
    std::size_t i = 0;
    for (; i + 4 <= n; i += 4) {
        Four v = hash34(Four{k0,k0,k0,k0}, Four{k1,k1,k1,k1}, [&](int w) {
            return Four{load_word(scripts[i], w), load_word(scripts[i+1], w),
                        load_word(scripts[i+2], w), load_word(scripts[i+3], w)};
        });
        std::memcpy(out + i, &v, sizeof(v));
    }
    if (i != n) scalar(scripts + i, n - i, k0, k1, out + i);
}

struct Sample { double ns; Word checksum; };

Sample measure(Kernel* kernel, const Script* scripts, std::size_t n) {
    constexpr int blocks = 20000;
    std::vector<Word> out(n);
    Word checksum = 0;
    auto start = std::chrono::steady_clock::now();
    for (int block = 0; block < blocks; ++block) {
        kernel(scripts, n, Word(block), ~Word(block), out.data());
        checksum ^= out[std::size_t(block) % n];
    }
    auto elapsed = std::chrono::steady_clock::now() - start;
    return {std::chrono::duration<double, std::nano>(elapsed).count() / (n * blocks),
            checksum};
}

int main() {
    constexpr Word k0 = 0x0706050403020100, k1 = 0x0f0e0d0c0b0a0908;
    std::array<Script, 97> scripts;
    std::mt19937_64 rng(157);
    for (auto& s : scripts) {
        for (auto& b : s) b = static_cast<unsigned char>(rng());
        s[0] = 0x51; s[1] = 0x20;
    }
    auto checks = scripts;
    for (int i = 0; i < 34; ++i) checks[0][i] = static_cast<unsigned char>(i);
    for (unsigned n = 1; n <= checks.size(); ++n) {
        std::vector<Word> a(n), b(n);
        scalar(checks.data(), n, k0, k1, a.data());
        avx2(checks.data(), n, k0, k1, b.data());
        // Published 34-byte SipHash-2-4 vector, interpreted little endian.
        if (a[0] != UINT64_C(0x12e0b01abb051238) || a != b) return EXIT_FAILURE;
    }
    std::puts("scripts,scalar_ns_per_hash,avx2_ns_per_hash,ratio_of_medians");
    for (auto n : {1u, 4u, 24u, 96u}) {
        std::array<double, 9> a{}, b{};
        for (std::size_t i = 0; i < a.size(); ++i) {
            Sample left{}, right{};
            if (i % 2 == 0) {
                left = measure(scalar, scripts.data(), n);
                right = measure(avx2, scripts.data(), n);
            } else {
                right = measure(avx2, scripts.data(), n);
                left = measure(scalar, scripts.data(), n);
            }
            if (left.checksum != right.checksum) return EXIT_FAILURE;
            a[i] = left.ns; b[i] = right.ns;
        }
        std::sort(a.begin(), a.end()); std::sort(b.begin(), b.end());
        std::printf("%u,%.2f,%.2f,%.2f\n", n, a[4], b[4], a[4] / b[4]);
    }
}
