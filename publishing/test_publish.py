import io
import os
import re
import shutil
import subprocess
import tarfile
import tempfile
import tomllib
import unittest
import zipfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from stand_ins import API_KEY, ROOT, Registries, Tamago

WORKFLOW = (ROOT / ".github/workflows/publish.yml").read_text()
COMMANDS = re.findall(r"run: (python3 publishing/publish\.py .*)", WORKFLOW)
RUST = tomllib.loads((ROOT / "rust/rust-toolchain.toml").read_text())["toolchain"]["channel"]
MODULE = "github.com/tamagoapi/tamago-sdk"
MADE_UP_ADDRESS = b"someone@" + b"example.com"


def run(folder, *command, **settings):
    ran = subprocess.run(command, cwd=folder, env={**os.environ, **settings}, capture_output=True, text=True)
    if ran.returncode:
        raise AssertionError(f"{command}\n{ran.stdout}\n{ran.stderr}")
    return ran.stdout.strip()


class Publishing(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        made = tempfile.TemporaryDirectory(ignore_cleanup_errors=True)
        cls.addClassCleanup(made.cleanup)
        cls.folder = Path(made.name)
        cls.repo = cls.folder / "sdk"
        cls.output = cls.folder / "output"
        names = run(ROOT, "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard").split("\0")[:-1]
        for name in filter(lambda name: (ROOT / name).is_file(), names):
            (cls.repo / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy(ROOT / name, cls.repo / name)
        run(cls.repo, "git", "init", "-q", "-b", "main")
        run(cls.repo, "git", "config", "user.name", "Tamago")
        run(cls.repo, "git", "config", "user.email", "support@tamagoapi.com")
        cls.commit("Start")
        cls.github = cls.folder / "github"
        run(cls.folder, "git", "init", "-q", "--bare", "-b", "main", str(cls.github))
        cls.registries = Registries(cls.github)
        cls.addClassCleanup(cls.registries.stop)
        cls.start = (cls.repo / "VERSION").read_text().strip()
        major, minor, patch = map(int, cls.start.split("."))
        cls.first, cls.second = (f"{major}.{minor + 1}.{number}" for number in (0, 1))
        cls.address = cls.registries.address
        (cls.folder / "npmrc").write_text(f"{cls.address.removeprefix('http:')}/npm/:_authToken=made-up\n")
        cls.settings = {
            "CARGO_HOME": str(cls.folder / "cargo"), "RUSTUP_TOOLCHAIN": RUST, "CRATES_INDEX": cls.address + "/crates",
            "CARGO_REGISTRIES_STAND_IN_INDEX": f"sparse+{cls.address}/crates/",
            "NPM_CONFIG_REGISTRY": cls.address + "/npm/", "NPM_CONFIG_FETCH_RETRIES": "0", "NPM_CONFIG_AUDIT": "false",
            "UV_HTTP_RETRIES": "0", "GOTOOLCHAIN": "local"}
        cls.publishes = cls.settings | {
            "CARGO_REGISTRY_DEFAULT": "stand-in", "CARGO_REGISTRIES_STAND_IN_TOKEN": "made-up",
            "NPM_CONFIG_USERCONFIG": str(cls.folder / "npmrc"),
            "UV_PUBLISH_URL": cls.address + "/pypi/legacy/", "UV_PUBLISH_TOKEN": "made-up",
            "UV_PUBLISH_CHECK_URL": cls.address + "/pypi/simple/",
            "GITHUB_API_URL": cls.address + "/github", "GITHUB_REPOSITORY": "tamagoapi/tamago-sdk",
            "GITHUB_TOKEN": "made-up"}
        cls.without_a_new_version = [cls.merge_without_a_new_version()]
        cls.merge_a_version(cls.first)
        cls.first_run = cls.workflow()
        cls.first_published = list(cls.registries.published)
        cls.packages = cls.folder / "first-packages"
        shutil.copytree(cls.repo / "packages", cls.packages)
        cls.without_a_new_version.append(cls.merge_without_a_new_version())
        tamago = Tamago(cls.folder)
        cls.addClassCleanup(tamago.stop)
        running = ThreadPoolExecutor()
        cls.addClassCleanup(running.shutdown)
        cls.uses = {use.__name__: running.submit(use, tamago) for use in (cls.rust, cls.go, cls.python, cls.typescript)}

    @classmethod
    def commit(cls, message):
        run(cls.repo, "git", "add", "--all")
        run(cls.repo, "git", "commit", "-q", "--no-gpg-sign", "--no-verify", "-m", message)

    @classmethod
    def merge(cls, message, name, text):
        cls.before = run(cls.repo, "git", "rev-parse", "HEAD")
        (cls.repo / name).write_text(text)
        cls.commit(message)
        run(cls.repo, "git", "push", "-q", str(cls.github), "main")

    @classmethod
    def merge_without_a_new_version(cls):
        cls.registries.published.clear()
        cls.merge("Say more", "README.md", (cls.repo / "README.md").read_text() + "\nMore.\n")
        return *cls.workflow(), list(cls.registries.published)

    @classmethod
    def merge_a_version(cls, version):
        page = (cls.repo / "CHANGELOG.md").read_text()
        head, line, rest = page.partition("\n- ")
        (cls.repo / "CHANGELOG.md").write_text(f"{head}\n- {version}: What {version} changes.{line}{rest}\n")
        cls.merge(f"Publish {version}", "VERSION", version + "\n")

    @classmethod
    def workflow(cls):
        """Runs the commands of publish.yml, which stops after the first one when that names no version."""
        cls.output.write_text("")
        shutil.rmtree(cls.repo / "packages", ignore_errors=True)
        return cls.jobs(COMMANDS)

    @classmethod
    def jobs(cls, commands):
        settings = {**os.environ, **cls.publishes, "BEFORE": cls.before, "GITHUB_OUTPUT": str(cls.output),
                    "GITHUB_SHA": run(cls.repo, "git", "rev-parse", "HEAD")}
        for command in commands:
            ran = subprocess.run(command, shell=True, cwd=cls.repo, env=settings, capture_output=True, text=True)
            if ran.returncode or not cls.output.read_text():
                break
        return ran.returncode, ran.stdout + ran.stderr

    def everything_of(self, version):
        return [f"crate {version}", f"npm {version}", f"tamagoapi-{version}-py3-none-any.whl",
                f"tamagoapi-{version}.tar.gz", f"release go/v{version}"]

    def test_the_workflow_runs_the_three_commands(self):
        self.assertEqual([command.split()[2] for command in COMMANDS], ["new-version", "build", "send"])
        build, _, publish = WORKFLOW.partition("\n  publish:\n")
        after_the_first = build.partition(COMMANDS[0])[2].split("\n      - ")[1:]
        for step in after_the_first:
            self.assertRegex(step, r"^if: \$\{\{ steps\.new\.outputs\.version \}\}\n")
        self.assertRegex(publish, r"^    needs: build\n    if: \$\{\{ needs\.build\.outputs\.version \}\}\n"
                                  r"    runs-on: ubuntu-latest\n    environment: registries\n")

    def test_a_merge_without_a_new_version_publishes_nothing(self):
        for status, said, published in self.without_a_new_version:
            self.assertEqual((status, published), (0, []), said)
            self.assertIn("No new version", said)

    def test_a_merge_with_a_new_version_publishes_all_four(self):
        status, said = self.first_run
        self.assertEqual((status, self.first_published), (0, self.everything_of(self.first)), said)
        release = self.registries.releases[f"go/v{self.first}"]
        self.assertEqual((release["name"], release["body"]), (self.first, f"What {self.first} changes."))
        marked = run(self.github, "git", "rev-parse", f"go/v{self.first}^{{commit}}")
        self.assertEqual(release["target_commitish"], marked)

    def test_what_is_published_is_what_was_checked(self):
        published = {
            f"tamagoapi-{self.first}.crate": self.registries.crates[self.first][1],
            f"tamagoapi-{self.first}.tgz": self.registries.npm[self.first][1]} | self.registries.files
        for name in published:
            if self.first in name:
                self.assertEqual(published[name], (self.packages / name).read_bytes(), name)

    def test_the_author_is_tamago_with_the_support_email(self):
        tamago = "Tamago <support@tamagoapi.com>"
        self.assertEqual(self.registries.crates[self.first][0]["authors"], [tamago])
        author = self.registries.npm[self.first][0]["author"]
        self.assertEqual(f"{author['name']} <{author['email']}>", tamago)
        with zipfile.ZipFile(self.packages / f"tamagoapi-{self.first}-py3-none-any.whl") as wheel:
            about = wheel.read(f"tamagoapi-{self.first}.dist-info/METADATA").decode()
        self.assertIn(f"\nAuthor-email: {tamago}\n", about)

    def test_started_again_after_a_stop_halfway_it_finishes(self):
        self.registries.published.clear()
        self.merge_a_version(self.second)
        self.addCleanup(setattr, self.registries, "takes_only", None)
        self.registries.takes_only = 0
        status, said = self.workflow()
        self.assertEqual((status != 0, self.registries.published), (True, []), said)
        for number in range(1, 6):
            self.registries.takes_only = 1
            status, said = self.jobs(COMMANDS[2:])
            self.assertEqual((status != 0, self.registries.published),
                             (True, self.everything_of(self.second)[:number]), said)
        self.registries.takes_only = None
        for again in (COMMANDS[2:], COMMANDS):
            status, said = self.jobs(again) if again is not COMMANDS else self.workflow()
            self.assertEqual((status, self.registries.published), (0, self.everything_of(self.second)), said)

    def test_each_package_installs_into_an_empty_folder_and_runs_the_example(self):
        for language, said in self.uses.items():
            with self.subTest(language):
                self.assertEqual(said.result(), "made-up payload")

    @classmethod
    def empty_folder(cls, language):
        folder = cls.folder / language
        folder.mkdir()
        return folder

    @classmethod
    def caller(cls, tamago):
        return {"TAMAGO_API_KEY": API_KEY, "SSL_CERT_FILE": str(tamago.trusted), "HTTPS_PROXY": tamago.address,
                "https_proxy": tamago.address, "NO_PROXY": "", "no_proxy": ""}

    @classmethod
    def rust(cls, tamago):
        folder = cls.empty_folder("rust")
        run(folder, "cargo", "init", "-q", "--name", "example", "--vcs", "none", **cls.settings)
        run(folder, "cargo", "add", "-q", f"tamagoapi@={cls.first}", "--registry", "stand-in", **cls.settings)
        run(folder, "cargo", "add", "-q", "tokio", "--features", "macros,rt-multi-thread", **cls.settings)
        shutil.copy(ROOT / "examples/rust/get_a_payload.rs", folder / "src/main.rs")
        (folder / "script.js").write_text("var madeUpSensorScript = 1;")
        run(folder, "cargo", "build", "-q", CARGO_PROFILE_DEV_DEBUG="0", **cls.settings)
        return run(folder, "target/debug/example", **cls.caller(tamago))

    @classmethod
    def go(cls, tamago):
        folder = cls.empty_folder("go")
        settings = cls.settings | {
            "GOWORK": "off", "GOPRIVATE": MODULE, "GOMODCACHE": str(cls.folder / "go-packages"),
            "GOFLAGS": "-modcacherw", "GIT_CONFIG_COUNT": "1", "GIT_CONFIG_VALUE_0": "https://" + MODULE,
            "GIT_CONFIG_KEY_0": f"url.{cls.github.as_uri()}.insteadOf"}
        shutil.copy(ROOT / "examples/go/payload/main.go", folder)
        run(folder, "go", "mod", "init", "example", **settings)
        run(folder, "go", "get", f"{MODULE}/go@v{cls.first}", **settings)
        run(folder, "go", "build", "-o", "example", ".", **settings)
        return run(folder, "./example", **cls.caller(tamago))

    @classmethod
    def python(cls, tamago):
        folder = cls.empty_folder("python")
        shutil.copy(ROOT / "examples/python/payload.py", folder)
        run(folder, "uv", "venv", "-q", "--no-project")
        run(folder, "uv", "pip", "install", "-q", "--index", cls.address + "/pypi/simple/", f"tamagoapi=={cls.first}")
        return run(folder, ".venv/bin/python", "payload.py", **cls.caller(tamago))

    @classmethod
    def typescript(cls, tamago):
        folder = cls.empty_folder("typescript")
        shutil.copy(ROOT / "examples/typescript/payload.mts", folder)
        run(folder, "npm", "init", "-y", **cls.settings)
        run(folder, "npm", "install", f"tamagoapi@{cls.first}", **cls.settings)
        return run(folder, "node", "--import", str(ROOT / "typescript/test/to-the-stand-in.ts"), "payload.mts",
                   TAMAGO_API_KEY=API_KEY, STAND_IN_PORT=str(tamago.port), NODE_EXTRA_CA_CERTS=str(tamago.trusted))

    def refuses(self, package, reason, change):
        with tempfile.TemporaryDirectory() as folder:
            packages = Path(folder, "packages")
            shutil.copytree(self.packages, packages)
            rewrite(packages / package, change)
            ran = subprocess.run(["python3", "publishing/publish.py", "check", packages], cwd=self.on_the_first,
                                 capture_output=True, text=True)
        self.assertNotEqual(ran.returncode, 0)
        self.assertIn(f"{package}: {reason}", ran.stderr)

    def test_a_package_that_holds_what_it_should_not(self):
        self.on_the_first = self.empty_folder("on-the-first")
        for name in ("LICENSE", "publishing/publish.py"):
            (self.on_the_first / name).parent.mkdir(exist_ok=True)
            shutil.copy(ROOT / name, self.on_the_first / name)
        (self.on_the_first / "VERSION").write_text(self.first + "\n")
        kept = f"tamagoapi-{self.first}"
        places = {
            f"{kept}.crate": (f"{kept}/", "tests/visits.rs", "LICENSE", "src/lib.rs"),
            f"{kept}.tgz": ("package/", "test/caller.ts", "LICENSE", "dist/index.js"),
            f"{kept}-py3-none-any.whl": ("", "tests/conftest.py", f"{kept}.dist-info/licenses/LICENSE",
                                         "tamagoapi/__init__.py"),
            f"{kept}.tar.gz": (f"{kept}/", "tests/conftest.py", "LICENSE", "src/tamagoapi/__init__.py"),
            f"go-v{self.first}.zip": (f"{MODULE}/go@v{self.first}/", "visit_test.go", "LICENSE", "tamago.go")}
        for package, (folder, test, licence, code) in places.items():
            with self.subTest(package):
                for other in (test, "cases/usage.json"):
                    self.refuses(package, f"{folder}{other} does not belong in it",
                                 lambda files: files | {folder + other: b"made up"})
                self.refuses(package, "expected the licence",
                             lambda files: {name: text for name, text in files.items() if name != folder + licence})
                self.refuses(package, "expected the licence", lambda files: files | {folder + licence: b"Another"})
                self.refuses(package, f"{folder}{code} holds an email address other than the support email",
                             lambda files: files | {folder + code: files[folder + code] + MADE_UP_ADDRESS})


def rewrite(package, change):
    if package.suffix in (".zip", ".whl"):
        with zipfile.ZipFile(package) as archive:
            files = {name: archive.read(name) for name in archive.namelist() if not name.endswith("/")}
        with zipfile.ZipFile(package, "w") as archive:
            for name, content in change(files).items():
                archive.writestr(name, content)
        return
    with tarfile.open(package) as archive:
        files = {entry.name: archive.extractfile(entry).read() for entry in archive if entry.isfile()}
    with tarfile.open(package, "w:gz") as archive:
        for name, content in change(files).items():
            entry = tarfile.TarInfo(name)
            entry.size = len(content)
            archive.addfile(entry, io.BytesIO(content))


if __name__ == "__main__":
    unittest.main()
