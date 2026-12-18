"""对照同一来宾的 SSH 原生只读结果，输出数量，不输出设备标识。"""
import json
import subprocess
from api import Client


def compare(client):
    host = client.origin.split("/")[2].split(":")[0]
    def native(command):
        return subprocess.check_output([
            "ssh", "-F", "/dev/null", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
            "-oConnectTimeout=8", "root@" + host, command], text=True, timeout=30)

    disks = json.loads(native("lsblk -bdJ -o NAME,SIZE,TYPE"))["blockdevices"]
    expected = {r["name"]: r["size"] for r in disks if r["type"] == "disk"}
    actual = client.call("disks")
    assert actual["mode"] == "native" and not actual["partial"]
    assert {r["name"]: r["capacity"] for r in actual["items"]} == expected
    print("disks", len(expected))
    pools = dict(line.split() for line in native("zpool list -Ho name,health").splitlines())
    actual = client.call("zfs/pools")
    assert actual["mode"] == "native" and actual["available"]
    assert {r["name"]: r["state"] for r in actual["items"]} == pools
    print("pools", len(pools))
    interfaces = json.loads(native("ip -j link show"))
    assert {(r["ifindex"], r["ifname"], r["mtu"]) for r in interfaces} == {
        (r["index"], r["name"], r["mtu"]) for r in client.call("network")["interfaces"]}
    print("interfaces", len(interfaces))
    assert client.call("monitor")["kernel"] == native("uname -r").strip()
    print("kernel ok")


if __name__ == "__main__" and __debug__:
    api = Client()
    api.login()
    try:
        compare(api)
    finally:
        api.logout()
