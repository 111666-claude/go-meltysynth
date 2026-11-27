#!/usr/bin/env python3
"""Inspect pmod/imod records of an SF2 file (read-only diagnostic tool).

Usage: python3 -I inspect_mods.py <file.sf2>
"""
import struct
import sys


def find_chunks(buf, start, end):
    """Yield (id, data_start, size) for sub-chunks inside a LIST region."""
    pos = start
    while pos < end:
        cid = buf[pos:pos + 4].decode("latin1")
        (size,) = struct.unpack_from("<I", buf, pos + 4)
        yield cid, pos + 8, size
        pos += 8 + size + (size & 1)


def main(path):
    with open(path, "rb") as f:
        buf = f.read()

    assert buf[0:4] == b"RIFF" and buf[8:12] == b"sfbk"
    pos = 12
    riff_end = len(buf)
    tables = {}
    while pos < riff_end:
        cid = buf[pos:pos + 4].decode("latin1")
        (size,) = struct.unpack_from("<I", buf, pos + 4)
        body = pos + 8
        if cid == "LIST":
            list_type = buf[body:body + 4].decode("latin1")
            if list_type == "pdta":
                for sub_id, data_start, sub_size in find_chunks(buf, body + 4, body + size):
                    tables[sub_id] = (data_start, sub_size)
        pos = body + size + (size & 1)

    def read_u16(off):
        return struct.unpack_from("<H", buf, off)[0]

    def read_bags(chunk):
        start, size = tables[chunk]
        n = size // 4
        bags = []
        for i in range(n):
            gen_idx = read_u16(start + i * 4)
            mod_idx = read_u16(start + i * 4 + 2)
            bags.append((gen_idx, mod_idx))
        return bags

    def read_mods(chunk):
        start, size = tables[chunk]
        assert size % 10 == 0, chunk
        n = size // 10
        mods = []
        for i in range(n):
            src, amt, dest, amt_src, transform = struct.unpack_from(
                "<hHhHH", buf, start + i * 10
            )
            mods.append((src, amt, dest, amt_src, transform))
        return mods

    pbag = read_bags("pbag")
    ibag = read_bags("ibag")
    pmod = read_mods("pmod")
    imod = read_mods("imod")

    def describe_source(word):
        # SF2 spec 8.1.2 bit layout
        cc = (word >> 7) & 1
        idx = word & 0x7F
        typ = (word >> 10) & 3
        polarity = (word >> 9) & 1
        direction = (word >> 8) & 1
        kind = {0: "linear", 1: "concave", 2: "convex", 3: "switch"}[typ]
        pol = "unipolar" if polarity == 0 else "bipolar"
        d = "increasing" if direction == 0 else "decreasing"
        if word == 0:
            return "none"
        if word == 0xFFFF:
            return "link-terminator"
        src = f"CC{idx}" if cc else {
            0: "none", 2: "key", 3: "velocity", 4: "keyPressure",
            6: "channelPressure", 10: "pitchBend", 13: "pitchBendSens",
        }.get(idx, f"general#{idx}")
        return f"{src}/{kind}/{pol}/{d}"

    def describe_dest(g):
        names = {
            8: "InitialFilterCutoff", 9: "InitialFilterQ",
            48: "InitialAttenuation", 5: "VibLfoToPitch",
            6: "ModLfoToPitch", 7: "ModEnvToPitch",
            10: "ModLfoToFilterCutoff", 11: "ModEnvToFilterCutoff",
            13: "ModLfoToVolume",
        }
        return names.get(g, f"gen{g}")

    def zone_mods(bags, mods, label):
        print(f"--- {label}: {len(mods)} modulator records, {len(bags)} bags")
        for i in range(len(bags) - 1):
            lo = bags[i][1]
            hi = bags[i + 1][1]
            zone = mods[lo:hi]
            if not zone:
                continue
            print(f" zone {i}: {len(zone)} mod(s)")
            for src, amt, dest, amt_src, transform in zone:
                print(
                    f"   src=0x{src & 0xFFFF:04x}({describe_source(src)})"
                    f" amt={amt} dest={describe_dest(dest)}"
                    f" amtSrc=0x{amt_src:04x}({describe_source(amt_src)})"
                    f" xform={transform}"
                )

    zone_mods(pbag, pmod, "pmod")
    zone_mods(ibag, imod, "imod")

    # histogram of (src, dest) pairs
    from collections import Counter
    c = Counter()
    for src, amt, dest, amt_src, transform in pmod + imod:
        if src == 0 and amt == 0 and dest == 0 and amt_src == 0 and transform == 0:
            continue
        c[(describe_source(src), describe_dest(dest), amt_src, transform)] += 1
    print("--- distinct (source, dest, amountSource, transform) histogram:")
    for key, count in sorted(c.items(), key=lambda kv: -kv[1]):
        print(f" {count:5d}  {key}")


if __name__ == "__main__":
    main(sys.argv[1])
