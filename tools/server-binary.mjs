#!/usr/bin/env node
// Path of the game server binary that `make server` builds. As a program it prints the path.
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

export const serverBinary = path.join(root, "apps/server-go/bin", process.platform === "win32" ? "mcity-server.exe" : "mcity-server");

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) console.log(serverBinary);
