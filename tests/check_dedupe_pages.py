"""Read-only QA for a local, idle RollMori Core. Prints aggregate counts only."""

import argparse
import http.client
import json
import sys
from urllib.parse import urlencode, urlsplit

CATEGORY = "cloud_intra_dup"
LIMIT = 80


class CheckError(Exception):
    pass


def require(ok, reason):
    if not ok:
        raise CheckError(reason)


def fetch(base, offset):
    url = urlsplit(base)
    require(url.scheme == "http" and url.hostname in ("127.0.0.1", "::1", "localhost")
            and url.path in ("", "/") and not (url.username or url.password or url.query or url.fragment),
            "expected a local HTTP origin")
    # No redirects or proxy settings. Never send the ledger elsewhere.
    conn = http.client.HTTPConnection(url.hostname, url.port, timeout=30)
    try:
        query = urlencode(dict(category=CATEGORY, limit=LIMIT, offset=offset))
        conn.request("GET", "/api/duplicates/overview?" + query)
        response = conn.getresponse()
        require(response.status == 200, "overview request failed")
        return json.load(response)
    finally:
        conn.close()


def check(base):
    seen = set()
    total = None
    sizes = []
    offset = 0
    while True:
        page = fetch(base, offset)
        require((page.get("category"), page.get("limit"), page.get("offset")) ==
                (CATEGORY, LIMIT, offset), "missing or mismatched pagination metadata")
        counts = [c["groups"] for c in page["breakdown"]["categories"] if c["key"] == CATEGORY]
        require(len(counts) == 1 and type(counts[0]) is int and counts[0] >= 0,
                "invalid category count")
        if total is None:
            total = counts[0]
        require(total == counts[0], "category count changed during traversal")
        items = page["insights"]
        require(isinstance(items, list) and len(items) == max(0, min(LIMIT, total - offset)),
                "page length does not match category count")
        for item in items:
            require(item["category"] == CATEGORY, "unexpected category")
            key = item["asset_id"]
            require(isinstance(key, str) and key and key not in seen, "missing or repeated group")
            seen.add(key)
        if offset >= total and offset > 0:
            break
        if items:
            sizes.append(len(items))
        offset += LIMIT
    require(len(seen) == total, "incomplete traversal")
    return dict(groups=total, unique_groups=len(seen), pages=len(sizes), page_sizes=sizes,
                beyond_end_groups=len(items))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("base_url", help="e.g. http://127.0.0.1:47891")
    try:
        print(json.dumps(check(parser.parse_args().base_url)))
    except CheckError as error:
        sys.exit(str(error))
    except (OSError, http.client.HTTPException, ValueError, KeyError, TypeError, AttributeError):
        sys.exit("Core unavailable or malformed response")
