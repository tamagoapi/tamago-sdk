import json
import os
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import urllib.error
import urllib.request
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
UNPUBLISHED = "0.0.0"
SUPPORT = "support@tamagoapi.com"
REPOSITORY = "github.com/tamagoapi/tamago-sdk"
CRATES_INDEX = os.environ.get("CRATES_INDEX", "https://index.crates.io")
NPM_REGISTRY = os.environ.get("NPM_CONFIG_REGISTRY", "https://registry.npmjs.org").rstrip("/")
PYPI_FILES = os.environ.get("UV_PUBLISH_CHECK_URL", "https://pypi.org/simple/")
LINES_OF_THE_BUILD = {
    "rust/Cargo.toml": [(f'version = "{UNPUBLISHED}"\n', 'version = "{}"\n'), ("publish = false\n", "")],
    "rust/Cargo.lock": [(f'name = "tamagoapi"\nversion = "{UNPUBLISHED}"\n', 'name = "tamagoapi"\nversion = "{}"\n')],
    "python/pyproject.toml": [
        (f'version = "{UNPUBLISHED}"\n', 'version = "{}"\n'),
        ('license = "MIT"\n', 'license = "MIT"\nlicense-files = ["LICENSE"]\n')],
    "typescript/package.json": [(f'  "version": "{UNPUBLISHED}",\n', '  "version": "{}",\n'), ('  "private": true,\n', "")],
}
PACKAGES = {
    "tamagoapi-{}.crate": (
        "tamagoapi-{}/", r"\.cargo_vcs_info\.json|Cargo\.(toml|toml\.orig|lock)|src/\w+\.rs", "LICENSE", "README.md"),
    "tamagoapi-{}.tgz": ("package/", r"package\.json|dist/\w+\.(js|d\.ts)", "LICENSE", "README.md"),
    "tamagoapi-{}-py3-none-any.whl": (
        "", r"tamagoapi/\w+\.py|tamagoapi-[0-9.]+\.dist-info/(WHEEL|RECORD)",
        "tamagoapi-{}.dist-info/licenses/LICENSE", "tamagoapi-{}.dist-info/METADATA"),
    "tamagoapi-{}.tar.gz": (
        "tamagoapi-{}/", r"PKG-INFO|pyproject\.toml(\.orig)?|src/tamagoapi/\w+\.py", "LICENSE", "README.md"),
    "go-v{}.zip": (
        REPOSITORY + "/go@v{}/", r"go\.(mod|sum)|(internal/\w+/)?(?!\w*_test\.go)\w+\.go", "LICENSE", "README.md"),
}


def run(folder, *command, **settings):
    if subprocess.run(command, cwd=folder, env={**os.environ, **settings}).returncode:
        sys.exit("Failed: " + " ".join(map(str, command)))


def git(folder, *args, **settings):
    return subprocess.check_output(["git", *args], cwd=folder, env={**os.environ, **settings}, text=True).strip()


def version_to_publish():
    text = (ROOT / "VERSION").read_text()
    if not re.fullmatch(r"(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){2}\n", text):
        sys.exit("VERSION: expected one line with three numbers, such as 1.2.3")
    return text.strip()


def what_it_changes(version):
    lines = re.findall(r"(?m)^- (\S+): (\S.*)$", (ROOT / "CHANGELOG.md").read_text())
    if [named for named, _ in lines[:1]] != ([] if version == UNPUBLISHED else [version]):
        sys.exit(f"CHANGELOG.md: expected its first line to say what {version} changes, as VERSION names it")
    return lines[0][1] if lines else ""


def new_version(before):
    version = version_to_publish()
    git(ROOT, "cat-file", "-e", before + "^{commit}")
    held = git(ROOT, "ls-tree", "--name-only", before, "VERSION")
    if version in (UNPUBLISHED, git(ROOT, "show", before + ":VERSION") if held else UNPUBLISHED):
        print("No new version, so nothing is published", file=sys.stderr)
    else:
        print(f"version={version}")


def copy_to_build(folder, version):
    git(ROOT, "clone", "-q", "--shared", "--no-checkout", str(ROOT), str(folder))
    git(folder, "reset", "-q")
    for name in git(ROOT, "ls-files", "-z", "--cached", "--others", "--exclude-standard").split("\0")[:-1]:
        if (ROOT / name).is_file():
            (folder / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy(ROOT / name, folder / name)
    for name, lines in LINES_OF_THE_BUILD.items():
        text = (folder / name).read_text()
        for old, new in lines:
            if text.count(old) != 1:
                sys.exit(f"{name}: expected once: {old.strip()}")
            text = text.replace(old, new.format(version))
        (folder / name).write_text(text)
    for language in ("rust", "python", "typescript"):
        shutil.copy(ROOT / "LICENSE", folder / language)


def build(packages):
    version = version_to_publish()
    what_it_changes(version)
    packages.mkdir(parents=True)
    with tempfile.TemporaryDirectory() as folder:
        copy = Path(folder, "copy")
        copy_to_build(copy, version)
        run(copy / "rust", "cargo", "package", "-q", "--locked", "--allow-dirty", "--no-verify", "-p", "tamagoapi")
        shutil.copy(copy / f"rust/target/package/tamagoapi-{version}.crate", packages)
        run(copy / "typescript", "npm", "ci", "--silent")
        run(copy / "typescript", "npm", "pack", "--silent", "--pack-destination", packages)
        run(copy / "python", "uv", "build", "-q", "--no-create-gitignore", "--out-dir", packages)
        shutil.copy(go_package(copy, Path(folder), version), packages / f"go-v{version}.zip")
    check(packages)


def go_package(copy, folder, version):
    git(copy, "add", "--all")
    tamago = {f"GIT_{role}_{part}": value for role in ("AUTHOR", "COMMITTER")
              for part, value in (("NAME", "Tamago"), ("EMAIL", SUPPORT))}
    git(copy, "tag", f"go/v{version}", git(copy, "commit-tree", git(copy, "write-tree"), "-m", version, **tamago))
    run(folder, "go", "mod", "download", f"{REPOSITORY}/go@v{version}", GOWORK="off", GOPROXY="direct", GOSUMDB="off",
        GOMODCACHE=str(folder / "go"), GOFLAGS="-modcacherw", GIT_CONFIG_COUNT="1",
        GIT_CONFIG_KEY_0=f"url.{copy.as_uri()}.insteadOf", GIT_CONFIG_VALUE_0="https://" + REPOSITORY)
    return folder / f"go/cache/download/{REPOSITORY}/go/@v/v{version}.zip"


def files_in(package):
    if package.suffix in (".zip", ".whl"):
        with zipfile.ZipFile(package) as archive:
            return {name: archive.read(name) for name in archive.namelist() if not name.endswith("/")}
    with tarfile.open(package) as archive:
        return {entry.name: archive.extractfile(entry).read() if entry.isreg() else None
                for entry in archive if not entry.isdir()}


def check(packages):
    version = version_to_publish()
    expected = {name.format(version): rules for name, rules in PACKAGES.items()}
    if {path.name for path in packages.iterdir() if path.suffix != ".attestation"} != set(expected):
        sys.exit(f"{packages}: expected the packages " + ", ".join(sorted(expected)))
    for package, (folder, code, licence, front_page) in expected.items():
        folder, licence, front_page = (part.format(version) for part in (folder, licence, front_page))
        files = files_in(packages / package)
        print(package, *sorted(files), sep="\n  ")
        for name, content in files.items():
            inside = name.removeprefix(folder)
            if content is None or not name.startswith(folder) or not (
                    inside in (licence, front_page) or re.fullmatch(code, inside)):
                sys.exit(f"{package}: {name} does not belong in it")
            for address in re.findall(rb"[\w.+-]+@[\w-]+(?:\.[\w-]+)+", content):
                if address != SUPPORT.encode():
                    sys.exit(f"{package}: {name} holds an email address other than the support email")
        if files.get(folder + licence) != (ROOT / "LICENSE").read_bytes():
            sys.exit(f"{package}: expected the licence")
        if folder + front_page not in files:
            sys.exit(f"{package}: expected the front page")


def ask(address, token=None, body=None):
    headers = {"user-agent": "tamago-sdk"} | ({"authorization": "Bearer " + token} if token else {})
    request = urllib.request.Request(address, json.dumps(body).encode() if body else None, headers)
    try:
        with urllib.request.urlopen(request, timeout=60) as answer:
            return answer.read().decode()
    except urllib.error.HTTPError as refusal:
        if refusal.code == 404 and not body:
            return None
        sys.exit(f"{address} answers with {refusal.code}")


def send(packages):
    version = version_to_publish()
    changes = what_it_changes(version)
    check(packages)
    published = ask(f"{CRATES_INDEX}/ta/ma/tamagoapi") or ""
    if version in [json.loads(line)["vers"] for line in published.splitlines()]:
        print("crates.io already has it", flush=True)
    else:
        with tempfile.TemporaryDirectory() as folder:
            copy = Path(folder, "copy")
            copy_to_build(copy, version)
            run(copy / "rust", "cargo", "publish", "--locked", "--allow-dirty", "--no-verify", "-p", "tamagoapi")
    if ask(f"{NPM_REGISTRY}/tamagoapi/{version}"):
        print("npm already has it", flush=True)
    else:
        run(ROOT, "npm", "publish", "--ignore-scripts", (packages / f"tamagoapi-{version}.tgz").resolve())
    run(ROOT, "uv", "publish", "--check-url", PYPI_FILES,
        *(path.resolve() for path in sorted(packages.glob("*.whl")) + sorted(packages.glob("*.tar.gz"))))
    release(version, changes)


def release(version, changes):
    releases = "{GITHUB_API_URL}/repos/{GITHUB_REPOSITORY}/releases".format(**os.environ)
    mark = f"go/v{version}"
    token = os.environ["GITHUB_TOKEN"]
    if ask(f"{releases}/tags/{mark}", token):
        print("GitHub already has its release", flush=True)
    else:
        ask(releases, token, {"tag_name": mark, "target_commitish": os.environ["GITHUB_SHA"],
                              "name": version, "body": changes})


if __name__ == "__main__":
    match sys.argv[1:]:
        case ["new-version", before]:
            new_version(before)
        case ["build", packages]:
            build(Path(packages).resolve())
        case ["check", packages]:
            check(Path(packages))
        case ["send", packages]:
            send(Path(packages))
        case _:
            sys.exit("Use new-version with the commit before, or build, check or send with a folder")
