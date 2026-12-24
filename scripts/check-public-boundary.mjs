#!/usr/bin/env node
// Public boundary check. This repository is public: every branch, commit, and
// pull request is visible immediately. Reject text that would leak a private
// repository name, a private issue reference, an internal work-session
// identifier, a vendor name, or a credential.
//
// The rule classes match the release scanner: private repository names,
// private issue numbers, internal session identifiers, vendor names, and
// credential shapes. The rules live in rules.json so that a change to them is
// reviewed like any other change.
//
// Usage:
//   node scripts/check-public-boundary.mjs           # tracked files
//   node scripts/check-public-boundary.mjs --history # every commit, for a first push
//
// --history needs a complete clone. It refuses a shallow clone, grafts, and
// replacement objects, because each one hides or swaps commits that a push
// would still publish in full. It also refuses a repository with no commits, and
// runs git without inherited GIT_* variables, which can redirect the scan.
import { execFileSync } from "node:child_process";
import { lstatSync, readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const root = process.argv[2] && !process.argv[2].startsWith("--") ? process.argv[2] : fileURLToPath(new URL("..", import.meta.url));
const rulesPath = join(root, "security/public-boundary/rules.json");
const rules = JSON.parse(readFileSync(rulesPath, "utf8"));
if (rules.version !== 1 || !Array.isArray(rules.rules)) {
  console.error("rules.json is not version 1");
  process.exit(2);
}
const allow = new Set(rules.allow ?? []);
const compiled = rules.rules.map((rule) => ({
  id: rule.id,
  pattern: new RegExp(rule.pattern, "i"),
}));

const history = process.argv.includes("--history");
const failures = [];

// GIT_GRAFT_FILE, GIT_DIR, and the like would change which history git reads.
const gitEnv = Object.fromEntries(
  Object.entries(process.env).filter(([name]) => !name.toUpperCase().startsWith("GIT_")));

function git(...args) {
  return execFileSync("git", ["--no-replace-objects", ...args],
    { cwd: root, env: gitEnv, encoding: "utf8", maxBuffer: 4_000_000 }).trim();
}

function requireCompleteHistory() {
  const problems = [];
  if (git("rev-parse", "--is-shallow-repository") !== "false") {
    problems.push("the clone is shallow");
  }
  // --git-path resolves symlinks, which hides a dangling one, so the path is
  // built on the common directory and inspected without following links.
  const grafts = git("rev-parse", "--path-format=absolute", "--git-common-dir") + "/info/grafts";
  let hasGrafts = false;
  try {
    lstatSync(grafts);
    hasGrafts = true;
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
  }
  if (hasGrafts) problems.push("info/grafts is present");
  const replacements = git("for-each-ref", "--format=%(refname)", "refs/replace");
  if (replacements !== "") problems.push("refs/replace has " + replacements.split("\n").length + " ref(s)");
  if (problems.length > 0) {
    console.error("incomplete history: " + problems.join("; ")
      + ". Fetch the full history and remove the grafts and replacements before running --history.");
    process.exit(2);
  }
}

function check(relative, text) {
  if (allow.has(relative)) return;
  for (const rule of compiled) {
    if (rule.pattern.test(text)) failures.push(relative + ": " + rule.id);
  }
}

function walk(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === ".git" || entry.name === "node_modules") continue;
    // Editor build output under editors/ is git-ignored, so it never ships,
    // and the IDE SDK it unpacks contains strings that look like tracker
    // keys. Only these names below editors/ are skipped; a build/ directory
    // anywhere else is still scanned.
    const fromRoot = dir.slice(root.length).replace(/^[\\/]/, "");
    if (fromRoot.startsWith("editors/") &&
        ["build", ".gradle", ".intellijPlatform", ".kotlin", "out"].includes(entry.name)) continue;
    const path = join(dir, entry.name);
    const info = statSync(path);
    if (info.isSymbolicLink()) {
      failures.push(path.slice(root.length) + ": symlink");
      continue;
    }
    if (info.isDirectory()) {
      walk(path);
      continue;
    }
    if (!info.isFile()) {
      failures.push(path.slice(root.length) + ": not a regular file");
      continue;
    }
    if (info.size > 1_000_000) {
      failures.push(path.slice(root.length) + ": larger than 1 MB");
      continue;
    }
    check(path.slice(root.length), readFileSync(path, "utf8"));
  }
}

if (history) {
  // A first push publishes every commit, so scan each one, not just the tip.
  requireCompleteHistory();
  const commits = git("rev-list", "--all").split("\n").filter(Boolean);
  if (commits.length === 0) {
    console.error("no commits to scan: --history needs at least one commit");
    process.exit(2);
  }
  for (const commit of commits) {
    const files = git("ls-tree", "-r", "--name-only", commit).split("\n").filter(Boolean);
    for (const file of files) {
      const text = git("show", commit + ":" + file);
      check(file, text);
    }
  }
} else {
  walk(root);
}

if (failures.length > 0) {
  for (const failure of failures) console.error(failure);
  console.error(failures.length + " boundary problem(s)");
  process.exit(1);
}
console.log(history ? "public boundary is clean across all commits" : "public boundary is clean");
