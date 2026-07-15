#!/usr/bin/env node

import { createHash } from "node:crypto";
import { execFile } from "node:child_process";
import { watch as watchCallback } from "node:fs";
import {
  constants,
  copyFile,
  mkdir,
  mkdtemp,
  open,
  readdir,
  readFile,
  realpath,
  rename,
  rm,
  stat,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { basename, dirname, isAbsolute, join, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);
const SELECTION_ID = "all_no_source_188_v1";
const EXPECTED_ACTION_COUNTS = new Map([
  ["download_probe_uploaded_no_source", 163],
  ["download_probe_unknown_no_source", 22],
  ["download_probe_store_no_source", 3],
]);
const PROJECT_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const DEFAULT_PLAN = join(PROJECT_ROOT, "runs/final-recovery-plan-with-no-source-20260715/recovery-plan.json");
const DEFAULT_MEDIA_ROOT = "/Volumes/2TB HDD/Music";
const DEFAULT_OUTPUT = "/Volumes/2TB HDD/iTunesMatchSalvage";
const POST_DIALOG_STABLE_MS = 5000;
const CANARY_PID = "F4AB2D0BF727285F";

const resolveTrackScript = `on run argv
  set oldPID to item 1 of argv
  set targetName to item 2 of argv
  set targetArtist to item 3 of argv
  set targetAlbum to item 4 of argv
  tell application "Music"
    set matches to every track of library playlist 1 whose persistent ID is oldPID
    if (count of matches) is 1 then
      set targetTrack to item 1 of matches
      if (name of targetTrack is not targetName) or (artist of targetTrack is not targetArtist) or (album of targetTrack is not targetAlbum) then error "旧Persistent IDのメタデータが復旧計画と一致しません"
      return (persistent ID of targetTrack) & tab & "persistent_id"
    end if
    if (count of matches) is greater than 1 then error "旧Persistent IDが重複しています"
    set matches to every track of library playlist 1 whose name is targetName and artist is targetArtist and album is targetAlbum
    if (count of matches) is 1 then
      set targetTrack to item 1 of matches
      return (persistent ID of targetTrack) & tab & "exact_metadata"
    end if
    set matches to every track of library playlist 1 whose name is targetName
    if (count of matches) is 1 then
      set targetTrack to item 1 of matches
      return (persistent ID of targetTrack) & tab & "unique_name"
    end if
    if (count of matches) is greater than 1 then
      set artistMatches to every track of library playlist 1 whose name is targetName and artist is targetArtist
      if (count of artistMatches) is 1 then
        set targetTrack to item 1 of artistMatches
        return (persistent ID of targetTrack) & tab & "name_artist"
      end if
      set albumMatches to every track of library playlist 1 whose name is targetName and album is targetAlbum
      if (count of albumMatches) is 1 then
        set targetTrack to item 1 of albumMatches
        return (persistent ID of targetTrack) & tab & "name_album"
      end if
      error "同名曲をアーティストまたはアルバムで一意に絞れません: count=" & (count of matches)
    end if
    error "曲名一致の対象曲がありません"
  end tell
end run`;

const triggerDownloadScript = `on run argv
  set targetPID to item 1 of argv
  tell application "Music"
    set matches to every track of library playlist 1 whose persistent ID is targetPID
    if (count of matches) is not 1 then error "対象曲を一意に取得できません"
    set targetTrack to item 1 of matches
    set currentLocation to ""
    try
      set currentLocation to POSIX path of (get location of targetTrack)
    end try
    if currentLocation is not "" then return "already_local" & tab & currentLocation
    download targetTrack
    return "started" & tab & ""
  end tell
end run`;

const inspectDownloadScript = `on run argv
  set targetPID to item 1 of argv
  set dialogFound to false
  tell application "System Events"
    if exists process "Music" then
      tell process "Music"
        repeat with candidateWindow in every window
          set messageText to ""
          try
            set messageText to (value of every static text of candidateWindow) as text
          end try
          if messageText contains "ダウンロード中に問題が起きました" and messageText contains "ファイルが壊れているようです" then set dialogFound to true
        end repeat
      end tell
    end if
  end tell
  set currentLocation to ""
  set currentStatus to ""
  tell application "Music"
    set matches to every track of library playlist 1 whose persistent ID is targetPID
    if (count of matches) is 1 then
      set targetTrack to item 1 of matches
      try
        set currentLocation to POSIX path of (get location of targetTrack)
      end try
      try
        set currentStatus to (cloud status of targetTrack) as text
      end try
    end if
  end tell
  if dialogFound then
    set dialogText to "dialog"
  else
    set dialogText to "none"
  end if
  return dialogText & tab & currentLocation & tab & currentStatus
end run`;

const dismissCorruptDialogScript = `tell application "System Events"
  if exists process "Music" then
    tell process "Music"
      repeat with candidateWindow in every window
        set messageText to ""
        try
          set messageText to (value of every static text of candidateWindow) as text
        end try
        if messageText contains "ダウンロード中に問題が起きました" and messageText contains "ファイルが壊れているようです" then
          if exists button "OK" of candidateWindow then click button "OK" of candidateWindow
        end if
      end repeat
    end tell
  end if
end tell`;

function usage() {
  console.log(`iTunes Match一時ダウンロード救出

Dry-run:
  node scripts/salvage_uploaded_downloads.mjs

Execute:
  node scripts/salvage_uploaded_downloads.mjs --execute --limit 1
  取得確認後は --limit 1 を外す。

Options:
  --plan PATH             最終recovery-plan.json（通常は指定不要）
  --media-root PATH       Musicメディアの監視ルート（通常は指定不要）
  --watch-root PATH       追加監視ルート（複数指定可）
  --output PATH           メディアルート外の永続出力先（通常は指定不要）
  --timeout-seconds N     1曲の監視時間（既定20秒）
  --actions ACTION        対象action（カンマ区切り。省略時は全188件）
  --limit N               今回試す未取得曲数（0は全件）
  --resolve-only          ダウンロードせずMusic上の現在ID解決だけ確認
  --execute               Musicへダウンロード命令を出す
  --self-test             Musicを使わず作成直後に消える模擬ファイルで監視を試験

Musicの終了・再起動、ライブラリへの追加、元ファイルの移動・削除は行いません。`);
}

function parseArgs(argv) {
  const result = {
    plan: DEFAULT_PLAN,
    mediaRoot: DEFAULT_MEDIA_ROOT,
    output: DEFAULT_OUTPUT,
    watchRoots: [],
    timeoutSeconds: 20,
    limit: 0,
    actions: "",
    execute: false,
    resolveOnly: false,
    selfTest: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const key = argv[i];
    if (key === "--execute") result.execute = true;
    else if (key === "--resolve-only") result.resolveOnly = true;
    else if (key === "--self-test") result.selfTest = true;
    else if (key === "--help" || key === "-h") result.help = true;
    else if (["--plan", "--media-root", "--watch-root", "--output", "--timeout-seconds", "--actions", "--limit"].includes(key)) {
      if (i + 1 >= argv.length) throw new Error(`${key} の値がありません`);
      const value = argv[++i];
      if (key === "--watch-root") result.watchRoots.push(value);
      else if (key === "--timeout-seconds") result.timeoutSeconds = Number(value);
      else if (key === "--limit") result.limit = Number(value);
      else result[key.slice(2).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = value;
    } else {
      throw new Error(`未知の引数: ${key}`);
    }
  }
  if (!Number.isInteger(result.timeoutSeconds) || result.timeoutSeconds < 3 || result.timeoutSeconds > 300) throw new Error("--timeout-seconds は3〜300秒です");
  if (!Number.isInteger(result.limit) || result.limit < 0) throw new Error("--limit は0以上の整数です");
  if (result.resolveOnly && result.execute) throw new Error("--resolve-only と --execute は同時指定できません");
  return result;
}

function sleep(ms) {
  return new Promise((resolvePromise) => setTimeout(resolvePromise, ms));
}

function safeName(value) {
  const cleaned = value.normalize("NFKC").replace(/[\\/:\0\n\r\t]/g, "_").replace(/\s+/g, " ").trim();
  return (cleaned || "untitled").slice(0, 100);
}

function metadataMatchText(value) {
  return String(value || "").normalize("NFKC").toLocaleLowerCase("ja-JP").replace(/[^\p{L}\p{N}]+/gu, "");
}

function candidateMatchScore(candidate, track) {
  const source = metadataMatchText(dirname(candidate.source_path));
  const name = metadataMatchText(track.name);
  const album = metadataMatchText(track.album);
  const artist = metadataMatchText(track.artist);
  let score = 0;
  if (name && source.includes(name)) score += 10000 + name.length;
  if (album && source.includes(album)) score += 1000 + album.length;
  if (artist && source.includes(artist)) score += 100 + artist.length;
  return score;
}

function inside(child, parent) {
  const rel = relative(parent, child);
  return rel === "" || (!rel.startsWith(`..${sep}`) && rel !== ".." && !isAbsolute(rel));
}

async function existsFile(path) {
  try {
    const info = await stat(path);
    return info.isFile() && info.size > 0;
  } catch {
    return false;
  }
}

async function sha256(path) {
  const hash = createHash("sha256");
  const file = await open(path, "r");
  try {
    const buffer = Buffer.allocUnsafe(1024 * 1024);
    let position = 0;
    for (;;) {
      const { bytesRead } = await file.read(buffer, 0, buffer.length, position);
      if (bytesRead === 0) break;
      hash.update(buffer.subarray(0, bytesRead));
      position += bytesRead;
    }
  } finally {
    await file.close();
  }
  return hash.digest("hex");
}

async function writeJSONAtomic(path, value) {
  const temp = `${path}.tmp-${process.pid}`;
  await writeFile(temp, `${JSON.stringify(value, null, 2)}\n`, { flag: "w" });
  await rename(temp, path);
}

function candidateFilename(path) {
  const name = basename(path).toLowerCase();
  if ([".ds_store", "desktop.ini"].includes(name)) return false;
  if (name.endsWith(".raw")) return false;
  if (/\.(jpg|jpeg|png|gif|webp|xml|plist|db|sqlite|sqlite-wal|sqlite-shm|log)$/i.test(name)) return false;
  return /\.(m4a|mp4|mp3|aac|alac|mov|download|tmp|temp|partial|part)$/i.test(name) || name.includes(".m4a.") || name.includes("download");
}

async function runAppleScript(script, args = []) {
  const { stdout } = await execFileAsync("osascript", ["-e", script, ...args], { timeout: 10000, maxBuffer: 1024 * 1024 });
  return stdout.trim();
}

async function triggerMusicDownload(pid) {
  const output = await runAppleScript(triggerDownloadScript, [pid]);
  const [result, location = ""] = output.split("\t");
  return { result, location };
}

async function resolveMusicTrack(track) {
  const output = await runAppleScript(resolveTrackScript, [track.persistent_id, track.name, track.artist, track.album]);
  const [persistentID = "", method = ""] = output.split("\t");
  if (!/^[0-9A-F]{16}$/.test(persistentID)) throw new Error(`現在のPersistent IDを取得できません: ${output}`);
  return { persistentID, method };
}

async function inspectMusicDownload(pid) {
  const output = await runAppleScript(inspectDownloadScript, [pid]);
  const [dialog = "none", location = "", cloudStatus = ""] = output.split("\t");
  return { dialog: dialog === "dialog", location, cloudStatus };
}

async function dismissCorruptDialog() {
  try {
    await runAppleScript(dismissCorruptDialogScript);
  } catch (error) {
    console.error(`警告: Musicエラーダイアログを閉じられませんでした: ${error.message}`);
  }
}

async function drainCandidate(candidate) {
  let info;
  try {
    info = await candidate.source.stat();
  } catch {
    return;
  }
  if (info.size <= candidate.copied) return;
  const buffer = Buffer.allocUnsafe(1024 * 1024);
  while (candidate.copied < info.size) {
    const want = Math.min(buffer.length, info.size - candidate.copied);
    const { bytesRead } = await candidate.source.read(buffer, 0, want, candidate.copied);
    if (bytesRead === 0) break;
    await candidate.destination.write(buffer, 0, bytesRead, candidate.copied);
    candidate.copied += bytesRead;
  }
  candidate.maxSize = Math.max(candidate.maxSize, info.size, candidate.copied);
}

async function captureAttempt({ track, roots, attemptDir, timeoutMs, trigger, inspect }) {
  await mkdir(attemptDir, { recursive: true });
  const candidates = new Map();
  const considering = new Set();
  const pendingConsiderations = new Set();
  const watchers = [];
  const watcherErrors = [];
  const startedAt = Date.now();
  let acceptingEvents = true;
  let candidateNumber = 0;

  async function consider(path) {
    const absolute = resolve(path);
    if (candidates.has(absolute) || considering.has(absolute) || !candidateFilename(absolute)) return;
    considering.add(absolute);
    let source;
    let destination;
    let registered = false;
    try {
      const info = await stat(absolute);
      if (!info.isFile() || info.mtimeMs < startedAt - 1500) return;
      source = await open(absolute, "r");
      candidateNumber++;
      const rawPath = join(attemptDir, `${String(candidateNumber).padStart(3, "0")}-${safeName(basename(absolute))}.raw`);
      destination = await open(rawPath, "w+");
      const candidate = { sourcePath: absolute, rawPath, source, destination, copied: 0, maxSize: 0 };
      candidates.set(absolute, candidate);
      registered = true;
      await drainCandidate(candidate).catch(() => {});
    } catch {
      // The path can disappear between the filesystem event and open().
    } finally {
      considering.delete(absolute);
      if (!registered) {
        if (destination) await destination.close().catch(() => {});
        if (source) await source.close().catch(() => {});
      }
    }
  }

  async function scanCandidates(root, depth = 0) {
    if (!acceptingEvents || depth > 4) return;
    let entries;
    try {
      entries = await readdir(root, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      if (!acceptingEvents) return;
      const path = join(root, entry.name);
      if (entry.isDirectory()) await scanCandidates(path, depth + 1);
      else if (entry.isFile()) await consider(path);
    }
  }

  const polling = (async () => {
    while (acceptingEvents) {
      for (const root of roots) await scanCandidates(root);
      await sleep(10);
    }
  })();

  for (const root of roots) {
    const watcher = watchCallback(root, { recursive: true }, (_eventType, filename) => {
      if (!acceptingEvents || !filename) return;
      const pending = consider(join(root, filename.toString())).catch(() => {});
      pendingConsiderations.add(pending);
      void pending.finally(() => pendingConsiderations.delete(pending));
    });
    watcher.on("error", (error) => {
      watcherErrors.push(new Error(`監視を開始できません ${root}: ${error.message}`));
    });
    watchers.push(watcher);
  }

  let triggerResult;
  let finishReason = "timeout";
  let inspection = { dialog: false, location: "", cloudStatus: "" };
  try {
    await sleep(200);
    triggerResult = await trigger(track);
    if (triggerResult.location && await existsFile(triggerResult.location)) {
      finishReason = "already_local";
      inspection.location = triggerResult.location;
    } else {
      let deadline = Date.now() + timeoutMs;
      let nextInspection = 0;
      let dialogSeenAt = 0;
      let lastCandidateGrowthAt = Date.now();
      while (Date.now() < deadline) {
        const sizeBeforeDrain = [...candidates.values()].reduce((sum, candidate) => sum + candidate.copied, 0);
        for (const candidate of candidates.values()) await drainCandidate(candidate).catch(() => {});
        const sizeAfterDrain = [...candidates.values()].reduce((sum, candidate) => sum + candidate.copied, 0);
        if (sizeAfterDrain > sizeBeforeDrain) {
          lastCandidateGrowthAt = Date.now();
          if (dialogSeenAt > 0) deadline = Math.max(deadline, Date.now() + POST_DIALOG_STABLE_MS);
        }
        if (dialogSeenAt === 0 && Date.now() >= nextInspection) {
          nextInspection = Date.now() + 300;
          try {
            inspection = await inspect(track);
            if (inspection.dialog) {
              finishReason = "server_file_corrupt";
              if (dialogSeenAt === 0) {
                dialogSeenAt = Date.now();
                deadline = Math.max(deadline, dialogSeenAt + POST_DIALOG_STABLE_MS);
              }
            }
            if (inspection.location && await existsFile(inspection.location)) {
              finishReason = "downloaded";
              break;
            }
          } catch (error) {
            inspection.error = error.message;
          }
        }
        if (dialogSeenAt > 0 && Date.now() - Math.max(dialogSeenAt, lastCandidateGrowthAt) >= POST_DIALOG_STABLE_MS) break;
        await sleep(50);
      }
    }
  } finally {
    acceptingEvents = false;
    for (const watcher of watchers) watcher.close();
    await polling;
    while (pendingConsiderations.size > 0) await Promise.allSettled([...pendingConsiderations]);
    for (const candidate of candidates.values()) {
      await drainCandidate(candidate).catch(() => {});
      await candidate.destination.sync().catch(() => {});
      await candidate.destination.close().catch(() => {});
      await candidate.source.close().catch(() => {});
    }
  }

  const captured = [];
  for (const candidate of candidates.values()) {
    if (!await existsFile(candidate.rawPath)) continue;
    const info = await stat(candidate.rawPath);
    captured.push({ source_path: candidate.sourcePath, raw_path: candidate.rawPath, size: info.size, sha256: await sha256(candidate.rawPath) });
  }
  for (const candidate of captured) candidate.match_score = candidateMatchScore(candidate, track);
  captured.sort((a, b) => b.match_score - a.match_score || b.size - a.size || a.source_path.localeCompare(b.source_path));
  return { triggerResult, finishReason, inspection, captured };
}

async function loadManifest(path, definition) {
  try {
    const value = JSON.parse(await readFile(path, "utf8"));
    if (value.schema_version !== 1 || value.recovery_plan_sha256 !== definition.recovery_plan_sha256 || value.selection_id !== SELECTION_ID) {
      throw new Error("既存manifestが今回の復旧計画と一致しません");
    }
    value.media_root = definition.media_root;
    value.watch_roots = definition.watch_roots;
    return value;
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
    return { schema_version: 1, created_at: new Date().toISOString(), updated_at: new Date().toISOString(), ...definition, runs: [], tracks: {} };
  }
}

async function runSelfTest() {
  const root = await mkdtemp(join(tmpdir(), "itunes-salvage-watch-"));
  const attemptDir = join(root, "capture");
  const sourcePath = join(root, "ephemeral.m4a.download");
  const expected = Buffer.concat([Buffer.from("self-test-header\n"), Buffer.alloc(256 * 1024, 0x5a), Buffer.from("\nself-test-tail")]);
  const started = Date.now();
  const result = await captureAttempt({
    track: { persistent_id: "SELFTEST", name: "self test" }, roots: [root], attemptDir, timeoutMs: 3000,
    trigger: async () => {
      void (async () => {
        await sleep(100);
        const file = await open(sourcePath, "w");
        await file.write(expected.subarray(0, 64 * 1024));
        await sleep(120);
        await file.write(expected.subarray(64 * 1024));
        await file.sync();
        await sleep(120);
        await rm(sourcePath);
        await file.close();
      })();
      return { result: "started", location: "" };
    },
    inspect: async () => ({ dialog: Date.now() - started > 800, location: "", cloudStatus: "uploaded" }),
  });
  const best = result.captured[0];
  if (!best || best.size !== expected.length || best.sha256 !== createHash("sha256").update(expected).digest("hex")) {
    throw new Error(`自己テスト失敗: expected=${expected.length} actual=${best?.size || 0}`);
  }
  await rm(root, { recursive: true, force: true });
  console.log(`SELF-TEST OK: 削除後も ${best.size} bytes、SHA-256一致で救出`);
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  if (args.help) return usage();
  if (args.selfTest) return runSelfTest();
  const planPath = await realpath(args.plan);
  const mediaRoot = await realpath(args.mediaRoot);
  const output = resolve(args.output);
  if (inside(output, mediaRoot)) throw new Error("--outputは監視対象Musicメディアルートの外へ置いてください（自己生成ファイルの誤捕捉を防止）");
  let defaultWatchRoot = mediaRoot;
  try {
    defaultWatchRoot = await realpath(join(mediaRoot, "Downloads-Music"));
  } catch {
    // Older Music versions may create the download directory lazily.
  }
  const roots = [defaultWatchRoot];
  for (const value of args.watchRoots) {
    const root = await realpath(value);
    if (!roots.includes(root)) roots.push(root);
  }
  for (const root of roots) if (inside(output, root)) throw new Error(`--outputは監視ルート外へ置いてください: ${root}`);

  const planBytes = await readFile(planPath);
  const plan = JSON.parse(planBytes);
  if (plan.schema_version !== 1 || !plan.read_only) throw new Error("読み取り専用の最終recovery-plan.jsonではありません");
  const tracks = plan.tracks.filter((track) => EXPECTED_ACTION_COUNTS.has(track.action)).sort((a, b) => {
    if (a.persistent_id === CANARY_PID) return -1;
    if (b.persistent_id === CANARY_PID) return 1;
    return a.persistent_id.localeCompare(b.persistent_id);
  });
  const actualActionCounts = new Map();
  for (const track of tracks) actualActionCounts.set(track.action, (actualActionCounts.get(track.action) || 0) + 1);
  for (const [action, expected] of EXPECTED_ACTION_COUNTS) {
    const actual = actualActionCounts.get(action) || 0;
    if (actual !== expected) throw new Error(`安全条件: ${action} は${expected}曲である必要があります。実際=${actual}`);
  }
  if (tracks.length !== 188 || new Set(tracks.map((track) => track.persistent_id)).size !== 188) {
    throw new Error(`安全条件: no-source一覧は一意な188曲である必要があります。実際=${tracks.length}`);
  }
  const requestedActions = new Set(args.actions.split(",").map((value) => value.trim()).filter(Boolean));
  for (const action of requestedActions) {
    if (!EXPECTED_ACTION_COUNTS.has(action)) throw new Error(`--actions に未対応のactionがあります: ${action}`);
  }
  const targetTracks = requestedActions.size > 0 ? tracks.filter((track) => requestedActions.has(track.action)) : tracks;

  await mkdir(join(output, "files"), { recursive: true });
  await mkdir(join(output, "captures"), { recursive: true });
  const manifestPath = join(output, "salvage-manifest.json");
  const planHash = createHash("sha256").update(planBytes).digest("hex");
  const manifest = await loadManifest(manifestPath, {
    recovery_plan_json: planPath,
    recovery_plan_sha256: planHash,
    selection_id: SELECTION_ID,
    action_counts: Object.fromEntries(EXPECTED_ACTION_COUNTS),
    media_root: mediaRoot,
    watch_roots: roots,
  });
  const pending = [];
  for (const track of targetTracks) {
    const destination = join(output, "files", `${track.persistent_id} - ${safeName(track.name)}.m4a`);
    if (await existsFile(destination)) {
      manifest.tracks[track.persistent_id] = { ...(manifest.tracks[track.persistent_id] || {}), name: track.name, action: track.action, status: "captured", output_path: destination, size: (await stat(destination)).size, sha256: await sha256(destination), last_checked_at: new Date().toISOString() };
      continue;
    }
    pending.push({ track, destination });
  }
  manifest.updated_at = new Date().toISOString();
  await writeJSONAtomic(manifestPath, manifest);
  console.log(`対象=${targetTracks.length} 取得済み=${targetTracks.length - pending.length} 未取得=${pending.length}`);
  if (args.resolveOnly) {
    const selected = args.limit > 0 ? pending.slice(0, args.limit) : pending;
    let resolvedCount = 0;
    for (let i = 0; i < selected.length; i++) {
      const { track } = selected[i];
      try {
        const resolved = await resolveMusicTrack(track);
        resolvedCount++;
        console.log(`[${i + 1}/${selected.length}] RESOLVED ${track.name}: ${track.persistent_id} -> ${resolved.persistentID} (${resolved.method})`);
      } catch (error) {
        console.error(`[${i + 1}/${selected.length}] NOT_RESOLVED ${track.name}: ${error.message}`);
      }
    }
    console.log(`解決確認: 成功=${resolvedCount} 失敗=${selected.length - resolvedCount}（ダウンロード命令0件）`);
    if (resolvedCount !== selected.length) process.exitCode = 2;
    return;
  }
  if (!args.execute) {
    console.log("DRY-RUN: Musicへのダウンロード命令は0件です。--executeで未取得だけを試します。");
    return;
  }

  const selected = args.limit > 0 ? pending.slice(0, args.limit) : pending;
  const runRecord = { started_at: new Date().toISOString(), execute: true, timeout_seconds: args.timeoutSeconds, selected: selected.length, items: [] };
  manifest.runs.push(runRecord);
  await writeJSONAtomic(manifestPath, manifest);

  for (let i = 0; i < selected.length; i++) {
    const { track, destination } = selected[i];
    const attemptID = new Date().toISOString().replace(/[:.]/g, "-");
    const attemptDir = join(output, "captures", track.persistent_id, attemptID);
    console.log(`[${i + 1}/${selected.length}] ${track.name} (${track.persistent_id}, ${track.action})`);
    const item = { persistent_id: track.persistent_id, name: track.name, action: track.action, started_at: new Date().toISOString(), attempt_dir: attemptDir };
    try {
      const resolved = await resolveMusicTrack(track);
      item.resolved_persistent_id = resolved.persistentID;
      item.resolve_method = resolved.method;
      if (resolved.persistentID !== track.persistent_id) console.log(`  現在IDへ解決: ${track.persistent_id} -> ${resolved.persistentID} (${resolved.method})`);
      const result = await captureAttempt({
        track, roots, attemptDir, timeoutMs: args.timeoutSeconds * 1000,
        trigger: () => triggerMusicDownload(resolved.persistentID),
        inspect: () => inspectMusicDownload(resolved.persistentID),
      });
      item.finish_reason = result.finishReason;
      item.cloud_status = result.inspection.cloudStatus || "";
      item.candidates = result.captured;
      let source = "";
      if (result.inspection.location && await existsFile(result.inspection.location)) source = result.inspection.location;
      else if (result.triggerResult?.location && await existsFile(result.triggerResult.location)) source = result.triggerResult.location;
      else if (result.captured.length > 0) source = result.captured[0].raw_path;
      if (source) {
        const tempDestination = `${destination}.tmp-${process.pid}`;
        await copyFile(source, tempDestination, constants.COPYFILE_EXCL);
        await rename(tempDestination, destination);
        const outputInfo = await stat(destination);
        item.status = "captured";
        item.output_path = destination;
        item.size = outputInfo.size;
        item.sha256 = await sha256(destination);
        manifest.tracks[track.persistent_id] = { name: track.name, action: track.action, resolved_persistent_id: resolved.persistentID, resolve_method: resolved.method, status: "captured", output_path: destination, size: item.size, sha256: item.sha256, captured_at: new Date().toISOString(), source_kind: result.captured.length > 0 ? "temporary_download_copy" : "native_download" };
        console.log(`  CAPTURED ${item.size} bytes -> ${destination}`);
      } else {
        item.status = "no_candidate";
        manifest.tracks[track.persistent_id] = { name: track.name, action: track.action, resolved_persistent_id: resolved.persistentID, resolve_method: resolved.method, status: "no_candidate", last_attempt_at: new Date().toISOString() };
        console.log(`  未取得 (${result.finishReason})。Music再起動後の次回実行で再試行対象です。`);
      }
      if (result.inspection.dialog) await dismissCorruptDialog();
    } catch (error) {
      item.status = "error";
      item.error = error.message;
      manifest.tracks[track.persistent_id] = { name: track.name, action: track.action, status: "error", error: error.message, last_attempt_at: new Date().toISOString() };
      console.error(`  ERROR: ${error.message}`);
      await dismissCorruptDialog();
    }
    item.finished_at = new Date().toISOString();
    runRecord.items.push(item);
    manifest.updated_at = new Date().toISOString();
    await writeJSONAtomic(manifestPath, manifest);
    await sleep(300);
  }
  runRecord.finished_at = new Date().toISOString();
  runRecord.captured = runRecord.items.filter((item) => item.status === "captured").length;
  runRecord.not_captured = runRecord.items.length - runRecord.captured;
  manifest.updated_at = new Date().toISOString();
  await writeJSONAtomic(manifestPath, manifest);
  console.log(`完了: 今回取得=${runRecord.captured} 未取得=${runRecord.not_captured}`);
  console.log(`manifest: ${manifestPath}`);
}

main().catch((error) => {
  console.error(`ERROR: ${error.stack || error.message}`);
  process.exitCode = 1;
});
