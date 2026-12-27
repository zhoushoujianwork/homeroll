"""Rebuild the offline photo index from the two local GeoNames archives.

Download cities15000.zip and alternatenames/CN.zip from
https://download.geonames.org/export/dump/ into a temporary directory.
Run python3 scripts/build_places.py /path/to/that/directory from the repo root.
No photos or user coordinates are involved. See core/internal/places/NOTICE.md.
"""
import collections
import gzip
import io
import pathlib
import sys
import zipfile


def rows(directory, name):
    with zipfile.ZipFile(directory / (name + ".zip")) as archive:
        with archive.open(name + ".txt") as entry:
            for line in io.TextIOWrapper(entry, encoding="utf-8"):
                yield line.rstrip("\n").split("\t")


def build(directory):
    cities = {p[0]: p for p in rows(directory, "cities15000") if p[6] == "P" and p[7] != "PPLX"}
    chinese = {}
    for row in rows(directory, "CN"):
        _, key, lang, label, preferred, _, colloquial, historic = row[:8]
        if key not in cities or lang not in ("zh", "zh-CN") or historic or colloquial:
            continue
        rank = (preferred == "1", lang == "zh-CN")
        if key not in chinese or rank > chinese[key][0]:
            chinese[key] = (rank, label)
    names = {key: chinese[key][1] if key in chinese else p[1] for key, p in cities.items()}
    counts = collections.Counter(names.values())
    data = []
    for key, p in cities.items():
        name = names[key]
        if p[8] in ("SG", "HK", "MO", "TW"):
            name = next((s for s in p[3].split(",") if all("\u4e00" <= c <= "\u9fff" for c in s) and s), name)
        if counts[name] > 1:
            name += f" ({p[8]}-{p[10]})"
        data.append(f"{float(p[4]):.4f}\t{float(p[5]):.4f}\t{name}\t{p[17]}\n")
    target = pathlib.Path("core/internal/places/cities.tsv.gz")
    target.write_bytes(gzip.compress("".join(sorted(data)).encode("utf-8"), mtime=0))
    print(f"Wrote {len(data)} places ({len(chinese)} localized names) to {target}")


if __name__ == "__main__":
    build(pathlib.Path(sys.argv[1]))
