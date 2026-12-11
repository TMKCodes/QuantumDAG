/*
 * Generates testdata/hoohash_v2_vectors.json from the HoohashV2 C reference: hoohash_v2.c on the
 * HoohashV2 branch of the hoohash repository, at commit 818308772eb5f4d5f95121314eae3c65a9501a4c.
 * The first PoW vector is the reference's own sanity vector (benchmark.c, main_test.c test case 0).
 *
 * Build and run (x86-64, no FMA):
 *   gcc -O2 -ffp-contract=off -I<hoohash> -I<blake3>/c gen_hoohash_v2_vectors.c <hoohash>/hoohash.c \
 *       <hoohash>/hoohash_v2.c <hoohash>/bigint.c <blake3>/c/build/libblake3.a -lm -o gen
 *   ./gen > hoohash_v2_vectors.json
 */
#include <stdio.h>
#include <stdint.h>
#include <string.h>
#include <math.h>
#include "hoohash.h"
#include "hoohash_v2.h"

static uint64_t splitmix64(uint64_t *s)
{
    uint64_t z = (*s += 0x9e3779b97f4a7c15ULL);
    z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9ULL;
    z = (z ^ (z >> 27)) * 0x94d049bb133111ebULL;
    return z ^ (z >> 31);
}

static void hex(const uint8_t *b, size_t n)
{
    for (size_t i = 0; i < n; i++)
        printf("%02x", b[i]);
}

static uint64_t bits(double d)
{
    uint64_t u;
    memcpy(&u, &d, sizeof(u));
    return u;
}

static State state;

static void pow_vector(const uint8_t *prev, int64_t ts, uint64_t nonce, int last)
{
    uint8_t out[DOMAIN_HASH_SIZE];
    memcpy(state.PrevHeader, prev, DOMAIN_HASH_SIZE);
    state.Timestamp = ts;
    state.Nonce = nonce;
    generateHoohashMatrix((uint8_t *)prev, state.mat);
    CalculateProofOfWorkValueV2(&state, out);
    printf("    {\"prevHeader\": \"");
    hex(prev, DOMAIN_HASH_SIZE);
    printf("\", \"timestamp\": %lld, \"nonce\": %llu, \"pow\": \"", (long long)ts, (unsigned long long)nonce);
    hex(out, DOMAIN_HASH_SIZE);
    printf("\"}%s\n", last ? "" : ",");
}

int main(void)
{
    uint64_t seed = 0x486f6f6861736856ULL; /* "HoohashV" */
    const int nPow = 128;
    const int nPrim = 600;

    printf("{\n  \"pow\": [\n");
    /* Sanity vector from the reference benchmark.c / main_test.c test case 0. */
    {
        uint8_t prev[DOMAIN_HASH_SIZE] = {0xa4, 0x9d, 0xbc, 0x7d, 0x44, 0xae, 0x83, 0x25, 0x38, 0x23, 0x59, 0x2f, 0xd3, 0x88, 0xf2, 0x19,
                                          0xf3, 0xcb, 0x83, 0x63, 0x9d, 0x54, 0xc9, 0xe4, 0xc3, 0x15, 0x4d, 0xb3, 0x6f, 0x2b, 0x51, 0x57};
        pow_vector(prev, 1725374568455LL, 7598630810654817703ULL, 0);
    }
    for (int k = 0; k < nPow; k++)
    {
        uint8_t prev[DOMAIN_HASH_SIZE];
        for (int i = 0; i < DOMAIN_HASH_SIZE; i += 8)
        {
            uint64_t r = splitmix64(&seed);
            memcpy(prev + i, &r, 8);
        }
        int64_t ts = 1700000000000LL + (int64_t)(splitmix64(&seed) % 100000000000ULL);
        uint64_t nonce = splitmix64(&seed);
        /* Several nonces per matrix, as a miner would. */
        for (int n = 0; n < 2; n++)
        {
            pow_vector(prev, ts, nonce + (uint64_t)n, k == nPow - 1 && n == 1);
        }
    }
    printf("  ],\n  \"primitives\": [\n");
    for (int k = 0; k < nPrim; k++)
    {
        double x;
        uint64_t r = splitmix64(&seed);
        double u = (double)(r >> 11) * 0x1.0p-53; /* [0,1) */
        switch (k % 5)
        {
        case 0: x = (u - 0.5) * 20.0; break;            /* small, both signs */
        case 1: x = u * 6.4e16; break;                  /* full PoW input range */
        case 2: x = -(u * 1e9); break;                  /* negative, x - (1+t) branch */
        case 3: x = (u - 0.5) * 2.0 * 3.141592653589793; break; /* reduced range */
        default: x = u * 1e6; break;
        }
        double e = (u - 0.5) * 2.9; /* HooExp's domain is sin+cos: |y| <= ~1.42 */
        printf("    {\"x\": \"%016llx\", \"sin\": \"%016llx\", \"cos\": \"%016llx\", \"y\": \"%016llx\", \"exp\": \"%016llx\"}%s\n",
               (unsigned long long)bits(x), (unsigned long long)bits(HooSin(x)), (unsigned long long)bits(HooCos(x)),
               (unsigned long long)bits(e), (unsigned long long)bits(HooExp(e)), k == nPrim - 1 ? "" : ",");
    }
    printf("  ]\n}\n");
    return 0;
}
