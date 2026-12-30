# INPUT: macOS install and native window entry points with private fixtures
# OUTPUT: Regression checks for Debug-only install and explicit native QA
# POS: Exercises workflow guards without installing or opening an app.

import contextlib
import io
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest
import urllib.error
from unittest.mock import Mock, call, patch

from tools.qa import native_window


@unittest.skipUnless(os.name == "posix", "tests the Bash installer")
class InstallerTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        root = pathlib.Path(temporary.name)
        scripts = root / "tools" / "package" / "macos"
        scripts.mkdir(parents=True)
        self.install = scripts / "install.sh"
        source = pathlib.Path(__file__).resolve().parents[1] / "package" / "macos" / "install.sh"
        shutil.copyfile(source, self.install)

        bin_dir = root / "bin"
        bin_dir.mkdir()
        self.write_executable(bin_dir / "uname", "printf 'Darwin\\n'\n")
        self.build_log = root / "build.log"
        self.write_executable(scripts / "build.sh", (
            'printf "%s\\n" "$ALVA_CHANNEL" "${ALVA_BUNDLE_ID-unset}" "${ALVA_DATA_DIR-unset}" '
            '> "$ALVA_TEST_BUILD_LOG"\n'
            'exit 47\n'
        ))
        self.home = root / "home"
        self.home.mkdir()
        self.environment = {
            "HOME": str(self.home),
            "PATH": f"{bin_dir}{os.pathsep}{os.defpath}",
            "ALVA_CHANNEL": "release",
            "ALVA_BUNDLE_ID": "work.alva.hub",
            "ALVA_DATA_DIR": str(root / "real-data"),
            "ALVA_TEST_BUILD_LOG": str(self.build_log),
        }

    def write_executable(self, path, body):
        path.write_text("#!/bin/sh\n" + body)
        path.chmod(0o700)

    def run_install(self, *args):
        return subprocess.run(
            ["bash", str(self.install), *args], env=self.environment, capture_output=True, text=True, timeout=5,
        )

    def test_refuses_release_install_before_build(self):
        result = self.run_install("release")
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertFalse(self.build_log.exists())

    def test_default_and_explicit_debug_override_inherited_release_options(self):
        for args in ((), ("debug",)):
            with self.subTest(args=args):
                self.build_log.unlink(missing_ok=True)
                result = self.run_install(*args)
                self.assertEqual(result.returncode, 47, result.stderr)
                self.assertEqual(self.build_log.read_text().splitlines(), ["debug", "unset", "unset"])
                self.assertFalse((self.home / "Applications").exists())

    def test_refuses_debug_path_link_to_formal_bundle(self):
        applications = self.home / "Applications"
        formal = applications / "Alva.app"
        formal.mkdir(parents=True)
        debug = applications / "Alva Debug.app"
        debug.symlink_to(formal, target_is_directory=True)
        result = self.run_install("debug")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertFalse(self.build_log.exists())
        self.assertEqual(debug.resolve(), formal.resolve())


class NativeWindowTests(unittest.TestCase):
    def test_only_capture_retries_while_current_frame_is_pending(self):
        def pending():
            return urllib.error.HTTPError("local", 400, "pending", {}, io.BytesIO(b"has not rendered its current view state"))

        png = b"\x89PNG\r\n\x1a\nframe"
        request = Mock(side_effect=[pending(), png])
        capture = call("/v1/debug/capture", {"view_id": "own"})
        with patch.object(native_window.time, "sleep") as pause:
            self.assertEqual(native_window.capture_current_frame(request, "own", float("inf")), png)
            self.assertEqual(request.call_args_list, [capture, capture])
            pause.assert_called_once()
            request = Mock(side_effect=[pending() for _ in range(5)])
            self.assertIsNone(native_window.capture_current_frame(request, "own", float("inf")))
            self.assertEqual(request.call_count, 5)
            request = Mock(side_effect=pending())
            self.assertIsNone(native_window.capture_current_frame(request, "own", 0))
            request.assert_called_once()

    def test_capture_fails_immediately_on_unrelated_error_or_invalid_pixels(self):
        for value in (urllib.error.HTTPError("local", 400, "invalid", {}, io.BytesIO(b"wrong view")), b"invalid"):
            request = Mock(side_effect=[value])
            with self.subTest(value=value), self.assertRaises(RuntimeError):
                native_window.capture_current_frame(request, "own", float("inf"))
            request.assert_called_once()

    def test_launch_requires_full_run_flag(self):
        for args in ([], ["--ru"]):
            with self.subTest(args=args), patch.object(sys, "argv", ["native_window.py", *args]), \
                    patch.object(sys, "platform", "darwin"), contextlib.redirect_stderr(io.StringIO()), \
                    patch.object(tempfile, "mkdtemp", side_effect=AssertionError("unexpected QA startup")):
                with self.assertRaises(SystemExit) as exit_status:
                    native_window.main()
                self.assertEqual(exit_status.exception.code, 2)

    @unittest.skipUnless(sys.platform == "darwin", "uses the macOS kernel process executable path")
    def test_cleanup_refuses_pid_with_matching_argv_only(self):
        claimed_path = pathlib.Path("/unused/AlvaWindowQA.app/Contents/MacOS/alva-window-qa")
        sleep = pathlib.Path("/bin/sleep").resolve()
        with subprocess.Popen([str(claimed_path), "10"], executable=sleep) as child:
            try:
                self.assertTrue(native_window.is_fixture_process(child.pid, sleep))
                with patch.object(os, "kill") as kill:
                    native_window.stop_launchservices_fixture(claimed_path, child.pid)
                    kill.assert_not_called()
            finally:
                child.terminate()
