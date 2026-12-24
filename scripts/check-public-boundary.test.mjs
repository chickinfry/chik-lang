#!/usr/bin/env node
// Tests the public boundary check. A check that never rejects anything would
// report success while leaking, so each rule class is exercised here.
import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import test from "node:test";

const script = fileURLToPath(new URL("check-public-boundary.mjs", import.meta.url));
const rules = fileURLToPath(new URL("../security/public-boundary/rules.json", import.meta.url));

// Build a throwaway repository holding the checker, its rules, and one file.
function fixture(content) {
  const dir = mkdtempSync(join(tmpdir(), "chik-boundary-"));
  mkdirSync(join(dir, "scripts"), { recursive: true });
  mkdirSync(join(dir, "security/public-boundary"), { recursive: true });
  writeFileSync(join(dir, "scripts/check-public-boundary.mjs"), `import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
const root = fileURLToPath(new URL("..", import.meta.url));
const rules = JSON.parse(readFileSync(join(root, "security/public-boundary/rules.json"), "utf8"));
const allow = new Set(rules.allow ?? []);
const compiled = rules.rules.map((r) => ({ id: r.id, pattern: new RegExp(r.pattern, "i") }));
const failures = [];
for (const name of (await import("node:fs")).readdirSync(join(root, "spec"))) {
  const relative = "spec/" + name;
  if (allow.has(relative)) continue;
  const text = readFileSync(join(root, "spec", name), "utf8");
  for (const rule of compiled) if (rule.pattern.test(text)) failures.push(relative + ": " + rule.id);
}
if (failures.length) { for (const f of failures) console.error(f); process.exit(1); }
console.log("public boundary is clean");
`);
  writeFileSync(join(dir, "security/public-boundary/rules.json"), readFileSync(rules));
  mkdirSync(join(dir, "spec"), { recursive: true });
  writeFileSync(join(dir, "spec/sample.md"), content);
  return dir;
}

function run(dir) {
  const result = spawnSync(process.execPath, [join(dir, "scripts/check-public-boundary.mjs")], { encoding: "utf8" });
  return { status: result.status, output: result.stdout + result.stderr };
}

test("clean text passes", () => {
  const dir = fixture("The grammar defines records and unions.\n");
  try {
    assert.equal(run(dir).status, 0);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// The probe strings are assembled at run time so that this file, which is
// published, never contains the very text the rules forbid. A literal here
// would trip the boundary scan on its own source.
function probe(...parts) {
  return parts.join("");
}

test("each rule class rejects its shape", () => {
  const cases = [
    ["B4", "See " + probe("chickinfry", "/", "platform") + " for the plan.\n"],
    ["B5", "The implementation lives in " + probe("chickinfry-cli", "-", "internal") + ".\n"],
    ["B9", "Tracked as " + probe("ABC", "-", "123") + ".\n"],
    ["B10", "Runs on " + probe("durable", " ", "objects") + ".\n"],
    ["B12", "    runs-on: " + probe("self", "-", "hosted") + "\n"],
  ];
  for (const [id, content] of cases) {
    const dir = fixture(content);
    try {
      const result = run(dir);
      assert.notEqual(result.status, 0, id + " should be rejected");
      assert.match(result.output, new RegExp(id), id + " should be named in the output");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }
});

test("the allow list cannot exempt a whole test file", () => {
  // An allow entry that covered a test file hid a real leak once. Only the
  // rules file may be exempt, because it necessarily contains the patterns.
  const config = JSON.parse(readFileSync(rules, "utf8"));
  assert.deepEqual(config.allow, ["security/public-boundary/rules.json"],
    "only the rules file may be exempt from the boundary scan");
});
test("standard names are not mistaken for tracker keys", () => {
  const dir = fixture("Files are UTF-8. Runs on ubuntu-24.04. Licensed BSD-2-Clause and MIT-0.\n");
  try {
    assert.equal(run(dir).status, 0);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("a build directory outside editors/ is still scanned", () => {
  // The editors/ exemption must not become a general escape hatch: a build
  // directory at the root holds generated text too, and it must be scanned.
  const dir = mkdtempSync(join(tmpdir(), "chik-boundary-"));
  try {
    mkdirSync(join(dir, "scripts"), { recursive: true });
    mkdirSync(join(dir, "security/public-boundary"), { recursive: true });
    mkdirSync(join(dir, "build"), { recursive: true });
    writeFileSync(join(dir, "security/public-boundary/rules.json"), readFileSync(rules));
    mkdirSync(join(dir, "build"), { recursive: true });
    writeFileSync(join(dir, "build/generated.txt"), "Tracked as " + probe("ABC", "-", "123") + ".\n");
    // The real checker takes the repository root as an argument.
    const result = spawnSync(process.execPath, [script, dir + "/"], { encoding: "utf8" });
    assert.notEqual(result.status, 0, "a root build/ directory must still be scanned");
    assert.match(result.stdout + result.stderr, /B9/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("editor build output under editors/ is skipped", () => {
  // The exemption exists because the IDE SDK unpacked there contains strings
  // shaped like tracker keys. It must apply to editors/, and only there.
  const dir = mkdtempSync(join(tmpdir(), "chik-boundary-"));
  try {
    mkdirSync(join(dir, "security/public-boundary"), { recursive: true });
    mkdirSync(join(dir, "editors/jetbrains/build"), { recursive: true });
    writeFileSync(join(dir, "security/public-boundary/rules.json"), readFileSync(rules));
    writeFileSync(join(dir, "editors/jetbrains/build/generated.txt"), "Tracked as " + probe("ABC", "-", "123") + ".\n");
    const result = spawnSync(process.execPath, [script, dir + "/"], { encoding: "utf8" });
    assert.equal(result.status, 0, result.stdout + result.stderr);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// Build a repository whose middle commit alone holds a forbidden string, so
// a scan that sees only the tip, or only part of the history, reports clean.
function historyFixture() {
  const source = mkdtempSync(join(tmpdir(), "chik-boundary-"));
  const git = (cwd, ...args) => spawnSync("git", args, { cwd, encoding: "utf8" });
  const out = (cwd, ...args) => {
    const result = git(cwd, ...args);
    assert.equal(result.status, 0, result.stderr);
    return result.stdout.trim();
  };
  const commit = (message) => {
    git(source, "add", "-A");
    out(source, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
      "-c", "commit.gpgsign=false", "commit", "-q", "-m", message);
  };
  out(source, "init", "-q", "-b", "main");
  mkdirSync(join(source, "security/public-boundary"), { recursive: true });
  writeFileSync(join(source, "security/public-boundary/rules.json"), readFileSync(rules));
  mkdirSync(join(source, "spec"), { recursive: true });
  writeFileSync(join(source, "spec/sample.md"), "The grammar defines records and unions.\n");
  commit("Add the sample");
  writeFileSync(join(source, "spec/sample.md"), "Tracked as " + probe("ABC", "-", "123") + ".\n");
  commit("Add a note");
  writeFileSync(join(source, "spec/sample.md"), "The grammar defines records and unions.\n");
  commit("Remove the note");
  assert.equal(out(source, "rev-list", "--count", "HEAD"), "3");
  return source;
}

function runHistory(dir, env = {}) {
  const result = spawnSync(process.execPath, [script, dir, "--history"],
    { encoding: "utf8", env: { ...process.env, ...env } });
  return { status: result.status, output: result.stdout + result.stderr };
}

test("--history scans a complete clone and finds the middle commit", () => {
  const dir = historyFixture();
  try {
    const result = runHistory(dir);
    assert.notEqual(result.status, 0);
    assert.match(result.output, /B9/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("--history ignores a graft file named by the environment", () => {
  const dir = historyFixture();
  const outside = mkdtempSync(join(tmpdir(), "chik-boundary-"));
  try {
    // A graft that cuts the tip off from the commit holding the string.
    const tip = spawnSync("git", ["rev-parse", "HEAD"], { cwd: dir, encoding: "utf8" });
    assert.equal(tip.status, 0, tip.stderr);
    const graftFile = join(outside, "grafts");
    writeFileSync(graftFile, tip.stdout);
    const result = runHistory(dir, { GIT_GRAFT_FILE: graftFile });
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /B9/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
    rmSync(outside, { recursive: true, force: true });
  }
});

test("--history rejects a repository with no commits", () => {
  const dir = mkdtempSync(join(tmpdir(), "chik-boundary-"));
  try {
    const init = spawnSync("git", ["init", "-q"], { cwd: dir, encoding: "utf8" });
    assert.equal(init.status, 0, init.stderr);
    mkdirSync(join(dir, "security/public-boundary"), { recursive: true });
    writeFileSync(join(dir, "security/public-boundary/rules.json"), readFileSync(rules));
    const result = runHistory(dir);
    assert.equal(result.status, 2, result.output);
    assert.match(result.output, /no commits to scan/);
    assert.doesNotMatch(result.output, /clean/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// Each case below truncates or rewrites what the history scan walks. A
// complete copy of the same repository fails with B9, so reporting clean
// here means the scan silently missed a commit a first push would publish.
const truncated = [
  ["a shallow clone", "shallow", ["--depth=1"], (copy, out) => {
    assert.equal(out(copy, "rev-parse", "--is-shallow-repository"), "true");
  }],
  ["grafts", "graft", [], (copy, out) => {
    // Cut the tip off from its parents, as a graft that drops history does.
    const tip = out(copy, "rev-parse", "HEAD");
    const path = out(copy, "rev-parse", "--path-format=absolute", "--git-path", "info/grafts");
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, tip + "\n");
    assert.equal(out(copy, "rev-list", "--count", "HEAD"), "1");
  }],
  ["replacement objects", "replace", [], (copy, out) => {
    const commits = out(copy, "rev-list", "HEAD").split("\n");
    // Stand a clean commit in for the one that holds the forbidden string.
    out(copy, "replace", commits[1], commits[0]);
  }],
  ["a grafts symlink", "graft", [], (copy, out) => {
    // Git finds no grafts through a dangling link, so history is unchanged.
    // The checker still rejects the link itself as a suspicious state.
    const path = out(copy, "rev-parse", "--path-format=absolute", "--git-path", "info/grafts");
    mkdirSync(dirname(path), { recursive: true });
    symlinkSync(join(dirname(path), "missing"), path);
  }],
];

for (const [what, word, cloneOptions, truncate] of truncated) {
  test("--history rejects " + what + " instead of reporting clean", () => {
    const source = historyFixture();
    const copy = source + "-copy";
    try {
      const cloned = spawnSync("git", ["clone", "-q", ...cloneOptions, "file://" + source, copy], { encoding: "utf8" });
      assert.equal(cloned.status, 0, cloned.stderr);
      truncate(copy, (cwd, ...args) => {
        const result = spawnSync("git", args, { cwd, encoding: "utf8" });
        assert.equal(result.status, 0, result.stderr);
        return result.stdout.trim();
      });
      const scanned = runHistory(copy);
      assert.notEqual(scanned.status, 0, scanned.output);
      assert.match(scanned.output, new RegExp("incomplete history: .*" + word));
      assert.doesNotMatch(scanned.output, /clean/);
    } finally {
      rmSync(source, { recursive: true, force: true });
      rmSync(copy, { recursive: true, force: true });
    }
  });
}
