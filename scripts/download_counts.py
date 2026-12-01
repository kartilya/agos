#!/usr/bin/env python3
"""Counts downloads of each release file from dl.getagos.app.

Reads Cloudflare's request analytics for the zone, so nothing is added to the
download path. Needs CLOUDFLARE_API_KEY (a token that can read the zone's
analytics) in the environment.

    python3 scripts/download_counts.py [days]

A count is the number of complete answers (status 200) for a file. A resumed
or ranged fetch answers 206 and is listed apart, since several can make up one
download. Cloudflare answers for at most 30 days back, so a longer span is cut
to that. It samples this data, so a count over a long span is an estimate.
"""

import datetime
import json
import os
import sys
import urllib.request

API = "https://api.cloudflare.com/client/v4"
ZONE = "getagos.app"
HOST = "dl.getagos.app"


def call(path, token, body=None):
    request = urllib.request.Request(
        API + path,
        data=json.dumps(body).encode() if body else None,
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
    )
    with urllib.request.urlopen(request, timeout=30) as answer:
        return json.load(answer)


def main():
    days = min(int(sys.argv[1]) if len(sys.argv) > 1 else 7, 30)
    token = os.environ.get("CLOUDFLARE_API_KEY")
    if not token:
        sys.exit("download_counts: set CLOUDFLARE_API_KEY")
    zone = call(f"/zones?name={ZONE}", token)["result"][0]["id"]
    now = datetime.datetime.now(datetime.timezone.utc)
    query = """
      query ($zone: String!, $since: Time!, $host: String!) {
        viewer { zones(filter: {zoneTag: $zone}) {
          httpRequestsAdaptiveGroups(
            limit: 1000, orderBy: [count_DESC],
            filter: {datetime_geq: $since, clientRequestHTTPHost: $host,
                     edgeResponseStatus_in: [200, 206]}
          ) { count dimensions { clientRequestPath edgeResponseStatus } }
        } }
      }"""
    since = (now - datetime.timedelta(days=days) + datetime.timedelta(minutes=5)).strftime("%Y-%m-%dT%H:%M:%SZ")
    answer = call("/graphql", token, {"query": query, "variables": {"zone": zone, "since": since, "host": HOST}})
    if answer.get("errors"):
        sys.exit(f"download_counts: {answer['errors'][0]['message']}")
    whole, partial = {}, {}
    for group in answer["data"]["viewer"]["zones"][0]["httpRequestsAdaptiveGroups"]:
        path = group["dimensions"]["clientRequestPath"]
        if "/agos-" not in path:
            continue
        bucket = whole if group["dimensions"]["edgeResponseStatus"] == 200 else partial
        bucket[path] = bucket.get(path, 0) + group["count"]
    print(f"Downloads from {HOST}, last {days} days")
    for path in sorted(set(whole) | set(partial)):
        extra = f"  (+{partial[path]} partial)" if path in partial else ""
        print(f"{whole.get(path, 0):6}  {path}{extra}")
    print(f"{sum(whole.values()):6}  total")


if __name__ == "__main__":
    main()
