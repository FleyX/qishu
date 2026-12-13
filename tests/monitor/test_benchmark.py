from dataclasses import replace
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from benchmark import Sample, measure, read_process


class BenchmarkTest(unittest.TestCase):
    def test_proc(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            proc = root / "12"
            proc.mkdir()
            (proc / "stat").write_text("12 (a ) b) S " + " ".join(map(str, range(4, 53))))
            (proc / "smaps_rollup").write_text("header\nRss:  300 kB\n")
            (proc / "io").write_text("wchar: 30\nwrite_bytes: 4096\ncancelled_write_bytes: 20\n")
            self.assertEqual(read_process(12, root), Sample(12, 22, 29, 300, 4096))
            (proc / "io").write_text("wchar: 30\n")
            with self.assertRaises(KeyError):
                read_process(12, root)

    def test_totals(self):
        a = Sample(10, 1, 100, 70000, 300)
        b = Sample(11, 1, 20, 10000, 100)
        frames = iter([(a, b), (replace(a, rss_kib=60000), replace(b, rss_kib=42400)),
                       (replace(a, ticks=160, written=500), replace(b, ticks=80, written=400))])
        waits = []
        result = measure(10, 100, frames.__next__, iter([10, 15, 22]).__next__, waits.append)
        self.assertEqual(waits, [5, 5])
        self.assertEqual(result, dict(elapsed_seconds=12, samples=3, cpu_percent=10,
                                     peak_rss_mib=100, below_100_mib=False, write_bytes=500))

    def test_invalid_window(self):
        a = Sample(10, 1, 100, 100, 300)
        b = Sample(11, 2, 20, 100, 100)
        for change in (dict(pid=12), dict(start=3), dict(ticks=19), dict(written=99)):
            frames = iter([(a, b), (a, replace(b, **change))])
            with self.assertRaises(ValueError):
                measure(1, 100, frames.__next__, iter([0, 1]).__next__, lambda _: None)
