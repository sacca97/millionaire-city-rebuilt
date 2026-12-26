import { execFileSync } from "node:child_process";
import path from "node:path";

// No vitest import here: globalSetup uses this file.
/** Repository root (the default cwd of the server command). */
export const SERVER_DIR = path.resolve(__dirname, "../../..");

/** The binary built by `make server`. */
export const DEFAULT_SERVER_CMD = execFileSync(process.execPath, [path.join(SERVER_DIR, "tools/server-binary.mjs")], { encoding: "utf8" }).trim();
