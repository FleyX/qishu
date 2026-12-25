"""只在临时目录操作文件，禁止调用真实 SSH、账户及服务命令。"""
from contextlib import redirect_stdout, redirect_stderr
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch, Mock

import guest
import send


class Deployment(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.stage = self.root / "stage"
        self.stage.mkdir()
        files = tuple(self.root / path.relative_to("/") for path in guest.FILES)
        for path in files:
            path.parent.mkdir(parents=True, exist_ok=True)
            (self.stage / path.name).write_bytes(b"new")
        panel = self.root / guest.PANEL.relative_to("/")
        state = self.root / guest.STATE.relative_to("/")
        for path in (panel, state):
            path.mkdir(parents=True)
        panel.parent.chmod(0o711)
        (panel / "config.json").write_text('{"listen":"[::]:9443"}')
        (state / "qishu.db").write_bytes(b"accounts")
        (state / "https.pem").write_bytes(b"certificate")
        self.enterContext(patch.multiple(
            guest, FILES=files, BIN=files[0], MARK=self.root / "mark",
            PANEL=panel, STATE=state, CONFIG=panel / "config.json",
            identity=Mock(return_value=(123, 123)), trusted=Mock(),
            verify_units=Mock(), verify_runtime=Mock(), panel=Mock(),
            check_services=Mock(), listening=Mock(return_value="*:9443"),
            ctl=Mock(return_value="enabled"), prop=Mock(return_value="inactive")))
        self.enterContext(patch.object(guest, "create"))
        self.enterContext(patch.object(guest.sys, "argv", ["guest", "192.0.2.1"]))
        self.enterContext(patch.object(send, "PASSWORD", self.root / "password"))
        self.log = self.enterContext(redirect_stdout(io.StringIO()))
        self.enterContext(redirect_stderr(self.log))
        real_run = subprocess.run

        def isolated(args, **kwargs):
            if args[0] == "runuser" and args[-1] == guest.STATE / "https.pem":
                return subprocess.CompletedProcess(args, 0, b"200\n403\n")
            if args[0] == "runuser" and args[-1] == guest.CONFIG:
                return subprocess.CompletedProcess(args, 0, guest.CONFIG.read_bytes())
            self.assertIn(args[0], ("cp", "diff", "install"))
            for arg in args[1:]:
                if isinstance(arg, Path):
                    self.assertTrue(arg.resolve().is_relative_to(self.root))
            return real_run(args, **kwargs)

        self.commands = self.enterContext(patch("subprocess.run", side_effect=isolated))

    def fresh(self):
        pipe = io.BytesIO()
        send.initialize(pipe)
        self.assertEqual(send.PASSWORD.stat().st_mode & 0o777, 0o600)
        with self.assertRaises(FileExistsError):
            send.initialize(pipe)
        with patch.object(guest, "preflight", return_value=None):
            guest.deploy(self.stage, io.BytesIO(pipe.getvalue()))
        guest.panel.assert_called_once_with("admin-init", "admin", data=pipe.getvalue())
        self.assertNotIn(pipe.getvalue().strip().decode(), self.log.getvalue())
        self.assertNotIn(pipe.getvalue().strip().decode(), str(self.commands.call_args_list))
        self.assertIn("https://192.0.2.1:9443", self.log.getvalue())
        send.PASSWORD.unlink()
        (self.stage / guest.BIN.name).write_bytes(b"upgrade")

    def test_repeat(self):
        self.fresh()
        for _ in range(2):
            guest.deploy(self.stage, io.BytesIO())
        self.assertFalse(send.PASSWORD.exists())
        self.assertEqual([call.args for call in guest.panel.call_args_list],
                         [("admin-init", "admin"), ("db-check",), ("db-check",)])
        copies = sorted(self.root.glob("qishu.*/qishu"))
        self.assertEqual(len(copies), 2)
        self.assertCountEqual([(state.parent / "binary").read_bytes() for state in copies],
                              [b"new", b"upgrade"])
        for state in [guest.STATE, *copies]:
            self.assertEqual((state / "qishu.db").read_bytes(), b"accounts")
            self.assertEqual((state / "https.pem").read_bytes(), b"certificate")

    def test_conflict(self):
        self.fresh()
        guest.BIN.write_bytes(b"external")
        guest.ctl.reset_mock()
        with self.assertRaisesRegex(RuntimeError, "清单"):
            guest.deploy(self.stage, io.BytesIO())
        guest.ctl.assert_not_called()

    def test_restore_before_start(self):
        self.fresh()
        guest.verify_units.side_effect = [None, RuntimeError("reload"), None]
        with self.assertRaisesRegex(RuntimeError, "reload"):
            guest.deploy(self.stage, io.BytesIO())
        self.assertEqual(guest.BIN.read_bytes(), b"new")
        self.assertIn("已恢复旧版", self.log.getvalue())

    def test_preserve_after_start(self):
        self.fresh()
        guest.listening.side_effect = RuntimeError("timeout")
        with self.assertRaisesRegex(RuntimeError, "timeout"):
            guest.deploy(self.stage, io.BytesIO())
        self.assertEqual(guest.BIN.read_bytes(), b"upgrade")
        guest.ctl.assert_called_with("stop", *reversed(guest.UNITS))
        self.assertEqual(next(self.root.glob("qishu.*/binary")).read_bytes(), b"new")

    def test_bad_digest(self):
        data = json.dumps([[1, "bad"]] * 3).encode() + b"\nx"
        with self.assertRaisesRegex(RuntimeError, "摘要"):
            guest.receive(self.stage, io.BytesIO(data))

    def test_no_inferred_url(self):
        for endpoint, config in [("127.0.0.1:7380", {}), ("*:7380", {"trustedProxies": ["x"]})]:
            self.assertNotIn("https://", guest.link(endpoint, "192.0.2.1", config))

    def test_transport(self):
        channel = Mock()
        channel.stdout = io.BytesIO(b"FRESH\nOK complete\n")
        channel.wait.return_value = 0
        with patch.dict(os.environ, CI=""), patch("subprocess.Popen") as ssh, \
                patch.object(send, "FILES", [self.stage / path.name for path in guest.FILES]), \
                patch.object(send, "Path", side_effect=lambda name: self.root if name == "local" else Path(name)), \
                patch("subprocess.run"):
            ssh.return_value.__enter__.return_value = channel
            send.deploy("root@192.0.2.1")
        self.assertIn("-oStrictHostKeyChecking=yes", ssh.call_args.args[0])
        password = send.PASSWORD.read_bytes()
        channel.stdin.write.assert_called_with(password)
        self.assertNotIn(password.decode().strip(), str(ssh.call_args))
        self.assertNotIn(password.decode().strip(), self.log.getvalue())

    def test_production_install_upgrade_and_isolation(self):
        marker = guest.PANEL.parent / "observe"
        guest.sys.argv[1] = "nas.example"
        manage, action = guest.production_mode(None, False)
        self.assertEqual((manage, action), (True, "fresh"))
        with patch.object(guest, "preflight", return_value=None), patch.object(guest, "check_observation_http") as probe:
            guest.deploy(self.stage, io.BytesIO(b"x" * 43 + b"\n"), True, manage=manage)
            self.assertFalse(marker.exists())
            probe.assert_called_with("*:9443", True)
        old = json.loads(guest.MARK.read_text())
        self.assertEqual(old["environment"], "prod")
        self.assertIn("https://nas.example:9443", self.log.getvalue())
        with self.assertRaisesRegex(RuntimeError, "清单"):
            guest.deploy(self.stage, io.BytesIO())
        with self.assertRaisesRegex(RuntimeError, "预检后安装状态变化"):
            guest.deploy(self.stage, io.BytesIO(), True)
        self.assertEqual(guest.production_mode(old, False), (True, "manage"))
        with patch.object(guest, "check_observation_http"):
            guest.deploy(self.stage, io.BytesIO(), True, old, True)
        guest.ctl.reset_mock()
        marker.write_bytes(b"unknown")
        with self.assertRaisesRegex(RuntimeError, "开关"):
            guest.deploy(self.stage, io.BytesIO(), True, old)
        guest.ctl.assert_not_called()

    def test_production_backup_directory(self):
        with patch("time.strftime", return_value="qishu.20261218-090807"):
            first = guest.backup_directory(True)
            self.assertEqual(first, self.root / "backup/qishu.20261218-090807")
            self.assertEqual(first.stat().st_mode & 0o777, 0o700)
            self.assertEqual(guest.backup_directory(True), first.with_name(first.name + ".1"))
            self.assertTrue(first.is_dir())
            guest.trusted.assert_called_with(first.parent, directory=True)

    def test_production_switch_and_upgrade(self):
        marker = guest.PANEL.parent / "observe"
        self.fresh()
        marker.touch(mode=0o644)
        old = guest.snapshot(True)
        guest.MARK.write_text(json.dumps(old))
        self.assertEqual(guest.production_mode(old, False), (False, "upgrade"))
        self.assertEqual(guest.production_mode(old, True), (True, "manage"))
        guest.deploy(self.stage, io.BytesIO(), True, old)
        old = json.loads(guest.MARK.read_text())
        with self.assertRaisesRegex(RuntimeError, "开关已变化"):
            guest.deploy(self.stage, io.BytesIO(), True, old, True, (0, 0, 0))
        self.assertTrue(marker.exists())
        with patch.object(guest, "check_observation_http") as probe:
            guest.deploy(self.stage, io.BytesIO(), True, old, True, guest.observation_identity())
            self.assertFalse(marker.exists())
            self.assertTrue(list(self.root.glob("backup/qishu.*/observe")))
            current = json.loads(guest.MARK.read_text())
            self.assertTrue(current["management"])
            guest.deploy(self.stage, io.BytesIO(), True, current, True)
            probe.assert_called_with("*:9443", True)
        with patch.object(guest, "run", return_value="200\n405"):
            guest.check_observation_http("*:9443", True)
        with patch.object(guest, "run", return_value="200\n403"), self.assertRaisesRegex(RuntimeError, "管理模式"):
            guest.check_observation_http("*:9443", True)

    def test_reject_ordinary_or_inaccessible_web(self):
        for result in ("200\n405", "403\n403"):
            with patch.object(guest, "run", return_value=result), self.assertRaisesRegex(RuntimeError, "观察模式"):
                guest.check_observation_http("*:7380")

    def test_production_unit_guard(self):
        guest.sys.argv[1] = "nas.example"
        binary = b"\x7fELF\x02\x01" + bytes(12) + b">\x00"
        files = [binary, b"helper", b"web"]
        specs = [[len(data), hashlib.sha256(data).hexdigest()] for data in files]
        payload = json.dumps(specs).encode() + b"\n" + b"".join(files)
        with patch.object(guest, "run", return_value="amd64"):
            for production, manage in ((True, False), (True, True), (False, False)):
                guest.receive(self.stage, io.BytesIO(payload), production, manage)
                self.assertEqual("QISHU_TLS_DNS_NAME=nas.example" in
                                 (self.stage / guest.DROP.name).read_text(), production)
                for unit in guest.UNITS:
                    self.assertEqual("ConditionPathExists=/etc/qishu/observe" in
                                     (self.stage / unit).read_text(), production and not manage)

    def test_production_preflight(self):
        channel = Mock()
        binary = b"\x7fELF\x02\x01" + bytes(12) + b">\x00"
        for ready in (b"READY arm64 fresh", b"READY amd64 unknown", b""):
            channel.stdout = io.BytesIO(ready)
            with self.assertRaises(SystemExit):
                send.check_production_target(channel, "nas.example", binary)
        channel.stdin.write.assert_not_called()

    def test_production_transport(self):
        channel = Mock()
        channel.stdout = io.BytesIO(b"READY amd64 fresh\nFRESH\nOK complete\n")
        channel.wait.return_value = 0
        files = [self.stage / path.name for path in guest.FILES]
        files[0].write_bytes(b"\x7fELF\x02\x01" + bytes(12) + b">\x00")
        password = self.root / "prod" / "admin.password"
        with patch.dict(os.environ, CI=""), patch("subprocess.Popen") as ssh, \
                patch.multiple(send, PROD_PASSWORD=password, FILES=files), \
                patch.object(send, "Path", side_effect=lambda name: self.root if name == "local" else Path(name)), \
                patch("subprocess.run") as run, patch("builtins.input", side_effect=AssertionError), \
                patch("sys.stdin.isatty", return_value=True), patch("sys.stdout.isatty", return_value=True):
            ssh.return_value.__enter__.return_value = channel
            send.deploy("root@nas.example", True)
        self.assertEqual([c.args[0] for c in run.call_args_list][-2:],
                         [["make", "check"], ["go", "test", "-tags", "embedded", "./..."]])
        for command in run.call_args_list[-2:]:
            self.assertEqual(command.kwargs["umask"], 0o022)
        self.assertEqual(password.stat().st_mode & 0o777, 0o600)
        self.assertFalse(send.PASSWORD.exists())
        channel.stdin.write.assert_called_with(password.read_bytes())
        self.assertNotIn(password.read_text().strip(), self.log.getvalue())

    def test_production_requires_terminal(self):
        with patch("sys.stdin.isatty", return_value=False), patch("subprocess.Popen") as ssh:
            with self.assertRaises(SystemExit):
                send.deploy("root@nas.example", True)
            ssh.assert_not_called()

    def test_ci(self):
        with patch.dict(os.environ, CI="1"), patch("subprocess.Popen") as ssh:
            with self.assertRaises(SystemExit):
                send.deploy("root@192.0.2.1")
            ssh.assert_not_called()


class Installation(unittest.TestCase):
    def test_config_access(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            panel = root / "etc" / "panel"
            with patch.multiple(guest, PANEL=panel, STATE=root / "state",
                                CONFIG=panel / "config.json", DROP=root / "drop" / "panel.conf",
                                run=Mock(), identity=Mock(return_value=(123, 123))), \
                    patch("os.chown"), patch("os.fchown"):
                previous = os.umask(0o077)
                try:
                    guest.create()
                finally:
                    os.umask(previous)
                self.assertEqual(panel.parent.stat().st_mode & 0o777, 0o711)
                self.assertEqual(panel.stat().st_mode & 0o777, 0o700)
                self.assertEqual(guest.CONFIG.stat().st_mode & 0o777, 0o600)
