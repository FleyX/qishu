"""两个独立会话基于同一采样策略并发提交。仅适用于独占来宾。"""
from concurrent.futures import ThreadPoolExecutor
from threading import Barrier
from api import Client


def race(api):
    original = api.call("monitor")["policy"]
    options = [dict(original, activeSeconds=i) for i in (6, 7, 8)
               if i != original["activeSeconds"]][:2]
    barrier = Barrier(2, timeout=15)

    def change(value):
        other = Client()
        other.login()
        try:
            assert other.call("monitor")["policy"] == original
            barrier.wait()
            try:
                other.call("monitor", dict(previous=original, policy=value))
            except AssertionError as exc:
                if exc.args != (("monitor", 409, 200),):
                    raise
                return None
            return value
        finally:
            other.logout()

    try:
        with ThreadPoolExecutor(2) as pool:
            results = list(pool.map(change, options))
        winner, = [v for v in results if v]
        assert api.call("monitor")["policy"] == winner
    finally:
        current = api.call("monitor")["policy"]
        if current in options:
            api.call("monitor", dict(previous=current, policy=original))
        assert api.call("monitor")["policy"] == original
    print("conflict ok")


if __name__ == "__main__" and __debug__:
    client = Client()
    client.login()
    try:
        race(client)
    finally:
        client.logout()
