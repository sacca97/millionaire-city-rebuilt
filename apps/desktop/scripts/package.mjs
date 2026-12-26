// Builds the desktop app for this OS and CPU into build/bin and packs it into dist/:
// Linux .tar.gz, .deb and .rpm; macOS .dmg; Windows NSIS installer.
//
// node scripts/package.mjs [--app-only] [--skip-client]      OPT=0 bundles the original art instead of public-opt
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const WAILS = "github.com/wailsapp/wails/v2/cmd/wails@v2.17.4"; // same version as in go.mod
const NFPM = "github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2";

const here = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const root = path.resolve(here, "../..");
const bin = path.join(here, "build/bin");
const dist = path.join(here, "dist");
const windows = process.platform === "win32";
const run = (cmd, args, { cwd = here, env = {}, shell = false } = {}) =>
  execFileSync(cmd, args, { stdio: "inherit", cwd, shell, env: { ...process.env, ...env } });
const version = JSON.parse(fs.readFileSync(path.join(here, "wails.json"), "utf8")).info.productVersion;
const goarch = { x64: "amd64", arm64: "arm64" }[process.arch];

if (!process.argv.includes("--skip-client")) {
  const optimised = fs.existsSync(path.join(root, "apps/client/public-opt")) && process.env.OPT !== "0";
  console.log(`[desktop] building the client (${optimised ? "optimised" : "original"} art)`);
  run("npm", ["run", "build", "-w", "@mcity/shared"], { cwd: root, shell: windows });
  run("npx", ["vite", "build"], { cwd: path.join(root, "apps/client"), shell: windows, env: optimised ? { MCITY_OPT: "1" } : {} });
}

// The game files, in the layout the server expects.
fs.rmSync(bin, { recursive: true, force: true });
const workspace = path.join(bin, "workspace");
const icon = "apps/desktop/assets/window-icon.ico"; // served as favicon
for (const part of ["assets", "apps/client/dist", icon]) fs.cpSync(path.join(root, part), path.join(workspace, part), { recursive: true });

run("go", ["run", WAILS, "build", "-s", "-m", "-trimpath", "-skipbindings",
  ...(process.platform === "linux" ? ["-tags", "webkit2_41"] : []), ...(windows ? ["-nsis", "-installscope", "user"] : [])]);

const app = path.join(bin, "Millionaire City.app");
if (process.platform === "darwin") {
  fs.renameSync(workspace, path.join(app, "Contents/Resources/workspace"));
  run("codesign", ["--force", "--deep", "--sign", "-", app]); // ad hoc: Apple silicon refuses unsigned programs
}
if (process.argv.includes("--app-only")) process.exit(0);

fs.rmSync(dist, { recursive: true, force: true });
fs.mkdirSync(dist);
const name = `millionaire-city-${version}`;
if (process.platform === "linux") {
  run("tar", ["-czf", path.join(dist, `${name}-linux-${goarch}.tar.gz`), "--transform", `s,^\\.,${name},`, "-C", bin, "."]);
  for (const kind of ["deb", "rpm"])
    run("go", ["run", NFPM, "package", "--config", "build/linux/nfpm.yaml", "--packager", kind, "--target", dist],
      { env: { VERSION: version, NFPM_ARCH: goarch, GOARCH: goarch } });
} else if (process.platform === "darwin") {
  run("hdiutil", ["create", "-volname", "Millionaire City", "-srcfolder", app, "-ov", "-format", "UDZO", path.join(dist, `${name}-macos-${goarch}.dmg`)]);
} else {
  const installer = fs.readdirSync(bin).find((f) => f.endsWith("-installer.exe"));
  fs.renameSync(path.join(bin, installer), path.join(dist, `${name}-windows-${goarch}-setup.exe`));
}
console.log(`[desktop] ${fs.readdirSync(dist).join(", ")}`);
