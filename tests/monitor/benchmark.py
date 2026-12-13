"""仅供手动隔离验收，读取两个 systemd 主进程的开销。"""

import argparse
from dataclasses import dataclass
import json
import os
from pathlib import Path
import platform
import subprocess
import time


@dataclass(frozen=True)
class Sample:
    pid: int
    start: int
    ticks: int
    rss_kib: int
    written: int


def read_process(pid, root=Path("/proc")):
    directory = root / str(pid)
    # 进程名可含空格和右括号，从最后的右括号后按字段号定位。
    def stat():
        return (directory / "stat").read_text().rsplit(")", 1)[1].split()

    fields = stat()
    io = dict(line.split(": ") for line in (directory / "io").read_text().splitlines())
    rss = next(line for line in (directory / "smaps_rollup").read_text().splitlines()
               if line.startswith("Rss:"))
    if fields[19] != stat()[19]:
        raise ValueError("进程已更换")
    return Sample(pid, int(fields[19]), int(fields[11]) + int(fields[12]),
                  int(rss.split()[1]), int(io["write_bytes"]))


def snapshot():
    result = []
    for unit in ("qishu-web.service", "qishu-helper.service"):
        pid = int(subprocess.check_output(
            ["systemctl", "show", "--property=MainPID", "--value", unit]))
        if pid <= 0:
            raise ValueError("服务未运行")
        result.append(read_process(pid))
    return tuple(result)


def measure(seconds, hz, sample=snapshot, clock=time.monotonic, sleep=time.sleep):
    first = previous = sample()
    start = now = clock()
    peak = sum(p.rss_kib for p in first)
    count = 1
    while now - start < seconds:
        sleep(min(5, seconds - (now - start)))
        current = sample()
        now = clock()
        for a, b in zip(previous, current, strict=True):
            if (a.pid, a.start) != (b.pid, b.start) or b.ticks < a.ticks or b.written < a.written:
                raise ValueError("服务重启或计数回退")
        peak = max(peak, sum(p.rss_kib for p in current))
        count += 1
        previous = current
    elapsed = now - start
    ticks = sum(b.ticks - a.ticks for a, b in zip(first, previous))
    writes = sum(b.written - a.written for a, b in zip(first, previous))
    return dict(elapsed_seconds=elapsed, samples=count, cpu_percent=100 * ticks / hz / elapsed,
                peak_rss_mib=peak / 1024, below_100_mib=peak < 102400, write_bytes=writes)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--build", required=True)
    parser.add_argument("--active", type=int, choices=range(5, 31), required=True)
    parser.add_argument("--idle", type=int, choices=range(60, 601), metavar="60..600", required=True)
    parser.add_argument("--history", choices=("on", "off"), required=True)
    parser.add_argument("--access", choices=("none", "overview"), required=True)
    parser.add_argument("--seconds", type=int, default=600)
    args = parser.parse_args()
    if args.seconds <= 0 or not args.build.strip():
        parser.error("需要正数时长与构建版本")
    try:
        environment = dict(os=platform.freedesktop_os_release()["PRETTY_NAME"],
                           kernel=platform.release(), arch=platform.machine(), cpus=os.cpu_count(),
                           ram_kib=int(Path("/proc/meminfo").read_text().splitlines()[0].split()[1]))
        result = measure(args.seconds, os.sysconf("SC_CLK_TCK"))
    except (OSError, subprocess.SubprocessError, ValueError, KeyError, IndexError, StopIteration):
        parser.exit(1, "测量无效，请核对服务稳定性、计数器和读取权限后重试。\n")
    print(json.dumps(dict(environment=environment, conditions=vars(args), **result)))


if __name__ == "__main__":
    main()
