"""在来宾临时池的关键状态暂停，逐次对照 Web、Helper 和原生结果。"""
from pathlib import Path
import shlex
import subprocess
import sys
from api import Client


def check(api, name, state):
    row, = [r for r in api.call("zfs/pools")["items"] if r["name"] == name]
    assert row["state"] == ("DEGRADED" if state == "degraded" else "ONLINE")
    if state == "snapshots":
        data = api.call("zfs/snapshots")
        for item in data["skipped"]:
            if item["pool"] == name:
                data = api.call("zfs/snapshots", dict(pool=name, ticket=item["ticket"], allowWake=True))
                break
        rows = [s for s in data["items"] if s["dataset"] == name+"/data"]
        assert len(rows) == 1001, len(rows)
        assert len({s["name"] for s in rows}) == len(rows)
    print("panel", state, row["state"], row["capacity"], flush=True)
    return row["capacity"]


def run(api):
    host = api.origin.split("/")[2].split(":")[0]
    script = Path(__file__).with_suffix(".sh").read_text()
    command = shlex.join(["bash", "-c", script, "storage", "isolated-kvm", "panel"])
    results = {}
    with subprocess.Popen(["ssh", "-T", "-F", "/dev/null", "-oStrictHostKeyChecking=yes",
                           "-oBatchMode=yes", "root@"+host, command], text=True,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as ssh:
        try:
            for line in ssh.stdout:
                if not line.startswith("check "):
                    print(line, end="", flush=True)
                    continue
                _, pool, stage = line.split()
                results[stage] = check(api, pool, stage)
                ssh.stdin.write("continue\n")
                ssh.stdin.flush()
        finally:
            ssh.stdin.close()
            ssh.wait(timeout=90)
        assert ssh.returncode == 0
    assert results["expanded"] > results["snapshots"] == results["degraded"]
    assert not any(r["name"] == pool for r in api.call("zfs/pools")["items"])


if __name__ == "__main__":
    if not __debug__ or sys.argv[1:] != ["isolated-kvm"]:
        raise SystemExit("需要指定 isolated-kvm 并启用断言")
    client = Client()
    client.login()
    try:
        run(client)
    finally:
        client.logout()
