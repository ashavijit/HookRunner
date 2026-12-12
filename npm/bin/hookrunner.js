#!/usr/bin/env node
const { spawnSync } = require("child_process");
const path = require("path");
const fs = require("fs");
const https = require("https");

const pkg = require("../package.json");
const platformMap = { linux: "linux", darwin: "darwin", win32: "windows" };
const archMap = { x64: "amd64", arm64: "arm64", ia32: "386" };

const osName = platformMap[process.platform];
const archName = archMap[process.arch];
if (!osName || !archName) {
  console.error(`Unsupported platform: ${process.platform}/${process.arch}`);
  process.exit(1);
}

const ext = process.platform === "win32" ? ".exe" : "";
const binName = `hookrunner-${osName}-${archName}${ext}`;
const binPath = path.join(__dirname, binName);

function run() {
  const res = spawnSync(binPath, process.argv.slice(2), { stdio: "inherit" });
  process.exit(res.status === null ? 1 : res.status);
}

if (fs.existsSync(binPath)) {
  run();
} else {
  const url = `https://github.com/ashavijit/HookRunner/releases/download/v${pkg.version}/${binName}`;
  const file = fs.createWriteStream(binPath);
  https.get(url, (res) => {
    if (res.statusCode >= 300 && res.statusCode < 400 && res.headers.location) {
      https.get(res.headers.location, (r2) => {
        r2.pipe(file);
        file.on("finish", () => {
          file.close();
          fs.chmodSync(binPath, 0o755);
          run();
        });
      });
      return;
    }
    res.pipe(file);
    file.on("finish", () => {
      file.close();
      fs.chmodSync(binPath, 0o755);
      run();
    });
  }).on("error", (err) => {
    console.error("Failed to download hookrunner:", err.message);
    process.exit(1);
  });
}
