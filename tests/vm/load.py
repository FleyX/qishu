"""隔离来宾限速并发回归，逐个客户端保留自己的会话。"""
from concurrent.futures import ThreadPoolExecutor
from statistics import quantiles
import sys
import time
from api import Client

paths = ("session", "network", "monitor", "tasks", "dashboard", "disks", "zfs/pools", "notifications")


def worker(index):
    api = Client()
    api.login()
    samples = []
    try:
        while time.monotonic() < deadline:
            start = time.monotonic()
            data = api.call(paths[(index + len(samples)) % len(paths)])
            if not isinstance(data, (list, dict)):
                raise ValueError("响应结构异常")
            samples.append(time.monotonic() - start)
            time.sleep(max(0, 1 - samples[-1]))
    finally:
        api.logout()
    return samples


if __name__ == "__main__":
    seconds = int(sys.argv[1])
    if seconds < 10:
        raise SystemExit(2)
    deadline = time.monotonic() + seconds
    with ThreadPoolExecutor(max_workers=6) as pool:
        values = [v for group in pool.map(worker, range(6)) for v in group]
    print("requests", len(values), "p95_ms", round(quantiles(values, n=100)[94]*1000, 1),
          "max_ms", round(max(values)*1000, 1))
