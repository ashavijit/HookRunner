import os
import platform
import subprocess
import sys
import urllib.request

VERSION = "0.57.0"


def _binary_name() -> str:
    sys_map = {"linux": "linux", "darwin": "darwin", "windows": "windows"}
    arch_map = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}
    os_name = sys_map.get(platform.system().lower(), "linux")
    arch_name = arch_map.get(platform.machine().lower(), "amd64")
    ext = ".exe" if os_name == "windows" else ""
    return f"hookrunner-{os_name}-{arch_name}{ext}"


def main() -> int:
    name = _binary_name()
    cache_dir = os.path.join(os.path.expanduser("~"), ".cache", "hookrunner", VERSION)
    os.makedirs(cache_dir, exist_ok=True)
    bin_path = os.path.join(cache_dir, name)
    if not os.path.exists(bin_path):
        url = f"https://github.com/ashavijit/HookRunner/releases/download/v{VERSION}/{name}"
        urllib.request.urlretrieve(url, bin_path)
        os.chmod(bin_path, 0o755)
    return subprocess.call([bin_path] + sys.argv[1:])


if __name__ == "__main__":
    sys.exit(main())
