import assert from "node:assert/strict";
import { execFile, execFileSync } from "node:child_process";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);
import crypto from "node:crypto";
import { mkdirSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { launchChromium } from "./browser-harness.mjs";
import { generateRandomPng, startMockServers } from "./mock-server.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const SCRATCH_DIR = path.join(os.homedir(), ".cache/agent-scratch/blabbrr-providers/catbox");
const CARGO_TARGET_DIR = path.join(SCRATCH_DIR, "target");

function buildRuneHarness() {
  mkdirSync(CARGO_TARGET_DIR, { recursive: true });
  execFileSync("cargo", ["build", "--manifest-path", path.join(__dirname, "rune/Cargo.toml")], {
    env: { ...process.env, CARGO_TARGET_DIR },
    stdio: "inherit",
  });
  return path.join(CARGO_TARGET_DIR, "debug/catbox-rune-harness");
}

async function runRune(bin, args, extraEnv = {}) {
  const { stdout } = await execFileAsync(bin, args, {
    env: { ...process.env, ...extraEnv },
    encoding: "utf8",
  });
  return JSON.parse(stdout);
}

async function verifySignedOutGet(url, expectedSha256, expectedLen) {
  const res = await fetch(url, {
    method: "GET",
    redirect: "manual",
    credentials: "omit",
    referrerPolicy: "no-referrer",
  });
  const buf = Buffer.from(await res.arrayBuffer());
  const actualSha = crypto.createHash("sha256").update(buf).digest("hex");
  return {
    status: res.status,
    contentType: res.headers.get("content-type"),
    sizeMatches: buf.length === expectedLen,
    sha256Matches: actualSha === expectedSha256,
  };
}

async function main() {
  const runeBin = buildRuneHarness();
  const mock = await startMockServers();
  const sampleDir = path.join(SCRATCH_DIR, "offline-samples");
  mkdirSync(sampleDir, { recursive: true });

  const png = generateRandomPng(16, 16);
  const pngPath = path.join(sampleDir, "sample.png");
  writeFileSync(pngPath, png.bytes);

  const exePath = path.join(sampleDir, "blocked.exe");
  writeFileSync(exePath, Buffer.from("MZ-synthetic-test-not-executable"));

  const session = await launchChromium(mock.appOrigin);
  const results = [];

  try {
    const endpoint = `${mock.mockOrigin}/user/api.php`;

    // 1. Valid anonymous upload — Chromium (separate origin)
    {
      const r = await session.evalUpload({
        endpoint,
        expectedReadOrigin: mock.mockOrigin,
        expectedReadPathPrefix: "/files/",
        filename: "sample.png",
        mimeType: "image/png",
        bytesBase64: png.bytes.toString("base64"),
      });
      assert.equal(r.jsResult.outcome, "ok");
      assert.equal(r.jsResult.readable, true);
      const lastReq = mock.requests.at(-1);
      assert.equal(lastReq.origin, mock.appOrigin);
      assert.equal(lastReq.cookie, null, "Chat cookie must not be sent to provider");
      assert.equal(lastReq.referer, null, "Referer must not be sent to provider");
      assert.equal(lastReq.xRequestedWith, null, "Chat X-Requested-With must not be sent");
      assert.equal(lastReq.hasUserhash, false);
      const get = await verifySignedOutGet(r.jsResult.url, png.sha256, png.bytes.length);
      assert.equal(get.status, 200);
      assert.equal(get.sizeMatches, true);
      assert.equal(get.sha256Matches, true);
      results.push({ case: "browser_anonymous_ok", status: "pass" });
    }

    // 2. Valid anonymous upload — Rune (Rust)
    {
      const r = await runRune(runeBin, [
        "upload",
        "--endpoint", endpoint,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", pngPath,
        "--filename", "sample.png",
        "--mime", "image/png",
        "--verify-get",
        "--print-url-for-mock",
      ]);
      assert.equal(r.outcome, "ok");
      assert.equal(r.retrieval.status, 200);
      assert.equal(r.retrieval.sizeMatches, true);
      assert.equal(r.retrieval.sha256Matches, true);
      const postReq = [...mock.requests].reverse().find((x) => x.method === "POST");
      assert.equal(postReq.cookie, null);
      assert.equal(postReq.referer, null);
      assert.equal(postReq.xRequestedWith, null);
      assert.equal(postReq.hasUserhash, false);
      results.push({ case: "rune_anonymous_ok", status: "pass" });
    }

    // 3. Valid account upload + deletefiles cleanup — Rune
    {
      const r = await runRune(
        runeBin,
        [
          "upload",
          "--endpoint", endpoint,
          "--expected-read-origin", mock.mockOrigin,
          "--expected-read-prefix", "/files/",
          "--file", pngPath,
          "--filename", "sample.png",
          "--mime", "image/png",
          "--verify-get",
          "--print-url-for-mock",
        ],
        { CATBOX_USERHASH: mock.validUserhash },
      );
      assert.equal(r.outcome, "ok");
      assert.equal(r.mode, "account");
      assert(!JSON.stringify(r).includes(mock.validUserhash), "userhash must not appear in output");
      const del = await runRune(
        runeBin,
        ["delete", "--endpoint", endpoint, "--files", r.mockFilename],
        { CATBOX_USERHASH: mock.validUserhash },
      );
      assert.equal(del.httpStatus, 200);
      const after = await fetch(r.mockUrl, { redirect: "manual" });
      assert.equal(after.status, 404, "deleted account file must return 404");
      results.push({ case: "rune_account_upload_and_delete", status: "pass" });
    }

    // 4. HTTP 200 plain-text API error — Browser & Rune
    {
      const br = await session.evalUpload({
        endpoint: `${endpoint}?mode=http_200_text_error`,
        expectedReadOrigin: mock.mockOrigin,
        expectedReadPathPrefix: "/files/",
        filename: "sample.png",
        mimeType: "image/png",
        bytesBase64: png.bytes.toString("base64"),
      });
      assert.equal(br.jsResult.outcome, "http_200_invalid_body");
      assert.equal(br.jsResult.reason, "not_a_url");

      const rr = await runRune(runeBin, [
        "upload",
        "--endpoint", `${endpoint}?mode=http_200_text_error`,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", pngPath,
      ]);
      assert.equal(rr.outcome, "http_200_invalid_body");
      assert.equal(rr.reason, "not_a_url");
      results.push({ case: "http_200_text_error_rejected", status: "pass" });
    }

    // 5. Blocked extension (.exe) & HTTP 412 / GIF limit / size limit
    {
      const brExe = await session.evalUpload({
        endpoint,
        expectedReadOrigin: mock.mockOrigin,
        expectedReadPathPrefix: "/files/",
        filename: "blocked.exe",
        mimeType: "application/octet-stream",
        bytesBase64: Buffer.from("MZ-test").toString("base64"),
      });
      assert.equal(brExe.jsResult.outcome, "http_error");
      assert.equal(brExe.jsResult.status, 412);

      const rrExe = await runRune(runeBin, [
        "upload",
        "--endpoint", endpoint,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", exePath,
        "--filename", "blocked.exe",
        "--mime", "application/octet-stream",
      ]);
      assert.equal(rrExe.outcome, "http_error");
      assert.equal(rrExe.httpStatus, 412);

      const rrGif = await runRune(runeBin, [
        "upload",
        "--endpoint", `${endpoint}?mode=gif_limit`,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", pngPath,
      ]);
      assert.equal(rrGif.outcome, "http_200_invalid_body");

      const rrSize = await runRune(runeBin, [
        "upload",
        "--endpoint", `${endpoint}?mode=size_limit`,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", pngPath,
      ]);
      assert.equal(rrSize.outcome, "http_error");
      assert.equal(rrSize.httpStatus, 413);
      results.push({ case: "blocked_ext_and_limits_rejected", status: "pass" });
    }

    // 6. Redirect rejection (must never follow 302 to another host)
    {
      const hitsBefore = mock.redirectHits.length;
      const br = await session.evalUpload({
        endpoint: `${endpoint}?mode=redirect`,
        expectedReadOrigin: mock.mockOrigin,
        expectedReadPathPrefix: "/files/",
        filename: "sample.png",
        mimeType: "image/png",
        bytesBase64: png.bytes.toString("base64"),
      });
      assert.equal(br.jsResult.outcome, "fetch_error");

      const rr = await runRune(runeBin, [
        "upload",
        "--endpoint", `${endpoint}?mode=redirect`,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", pngPath,
      ]);
      assert.equal(rr.outcome, "redirect_rejected");
      assert.equal(rr.httpStatus, 302);
      assert.equal(mock.redirectHits.length, hitsBefore, "Redirect sink must never be contacted");
      results.push({ case: "redirect_rejected_both_clients", status: "pass" });
    }

    // 7. Unreadable cross-origin response (missing CORS header)
    // Demonstrates simple multipart POST still reaches server even when JS cannot read response!
    {
      const storedBefore = mock.stored.size;
      const br = await session.evalUpload({
        endpoint: `${endpoint}?mode=no_cors`,
        expectedReadOrigin: mock.mockOrigin,
        expectedReadPathPrefix: "/files/",
        filename: "sample.png",
        mimeType: "image/png",
        bytesBase64: png.bytes.toString("base64"),
      });
      assert.equal(br.jsResult.outcome, "fetch_error");
      assert.equal(br.jsResult.readable, false);
      assert.equal(mock.stored.size, storedBefore + 1, "POST still arrived and stored file without preflight");
      assert.ok(
        br.network.failures.some((f) => f.corsErrorStatus || f.blockedReason),
        "CDP must record CORS block on response",
      );

      // Rune (non-browser) still reads it cleanly
      const rr = await runRune(runeBin, [
        "upload",
        "--endpoint", `${endpoint}?mode=no_cors`,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", pngPath,
      ]);
      assert.equal(rr.outcome, "ok");
      results.push({ case: "missing_cors_orphan_hazard_detected", status: "pass" });
    }

    // 8. Unexpected / malicious returned URL rejected
    {
      for (const mode of ["bad_url_host", "bad_url_creds"]) {
        const br = await session.evalUpload({
          endpoint: `${endpoint}?mode=${mode}`,
          expectedReadOrigin: mock.mockOrigin,
          expectedReadPathPrefix: "/files/",
          filename: "sample.png",
          mimeType: "image/png",
          bytesBase64: png.bytes.toString("base64"),
        });
        assert.equal(br.jsResult.outcome, "http_200_invalid_body");

        const rr = await runRune(runeBin, [
          "upload",
          "--endpoint", `${endpoint}?mode=${mode}`,
          "--expected-read-origin", mock.mockOrigin,
          "--expected-read-prefix", "/files/",
          "--file", pngPath,
        ]);
        assert.equal(rr.outcome, "http_200_invalid_body");
      }
      results.push({ case: "unexpected_url_rejected", status: "pass" });
    }

    // 9. Interrupted transfer (connection drop)
    {
      const br = await session.evalUpload({
        endpoint: `${endpoint}?mode=drop_connection`,
        expectedReadOrigin: mock.mockOrigin,
        expectedReadPathPrefix: "/files/",
        filename: "sample.png",
        mimeType: "image/png",
        bytesBase64: png.bytes.toString("base64"),
      });
      assert.equal(br.jsResult.outcome, "fetch_error");

      const rr = await runRune(runeBin, [
        "upload",
        "--endpoint", `${endpoint}?mode=drop_connection`,
        "--expected-read-origin", mock.mockOrigin,
        "--expected-read-prefix", "/files/",
        "--file", pngPath,
      ]);
      assert.equal(rr.outcome, "network_error");
      results.push({ case: "interrupted_transfer_handled", status: "pass" });
    }

    console.log(
      JSON.stringify(
        {
          suite: "catbox-offline-harness",
          allPassed: true,
          passedCount: results.length,
          results,
        },
        null,
        2,
      ),
    );
  } finally {
    await session.close();
    await mock.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
