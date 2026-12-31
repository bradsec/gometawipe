import { Engine, isVideo, kindOf as fileKind } from "./engine.js";
import { zip } from "./zip.js";

const $ = (id) => document.getElementById(id);
const engine = new Engine();
engine.prepare();
let items = [];
let current = null;
let nextID = 1;
let archive;

// Values from files are untrusted, so text only ever enters the page as text nodes.
function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
    else if (key in node && key !== "list") node[key] = value;
    else node.setAttribute(key, value);
  }
  node.append(...children.flat().filter((c) => c !== null && c !== undefined && c !== false));
  return node;
}

const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

function kindOf(list) {
  return list.every((i) => i.kind === list[0].kind) ? list[0].kind : "file";
}

function size(n) {
  if (n < 1024) return `${n} B`;
  if (n < 1 << 20) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1 << 30) return `${(n / (1 << 20)).toFixed(1)} MB`;
  return `${(n / (1 << 30)).toFixed(2)} GB`;
}

function cleanName(name) {
  const dot = name.lastIndexOf(".");
  return dot > 0 ? `${name.slice(0, dot)}_clean${name.slice(dot)}` : `${name}_clean`;
}

// Findings

const labels = {
  __proto__: null, // names come from files and must not reach Object.prototype
  Make: "Camera maker", Model: "Camera model", BodySerialNumber: "Camera serial number",
  LensModel: "Lens", LensSerialNumber: "Lens serial number", HostComputer: "Computer",
  Artist: "Artist", CameraOwnerName: "Camera owner", Copyright: "Copyright", creator: "Creator", rights: "Rights",
  DateTime: "Last changed", DateTimeOriginal: "Taken", DateTimeDigitized: "Digitised", CreateDate: "Created", ModifyDate: "Modified",
  Software: "Software", CreatorTool: "Created with", Description: "Description", description: "Description", title: "Title",
  docname: "File name", "export-filename": "Export path", absref: "File path", DigitalSourceType: "Source type",
  "data tracks": "Data tracks", artwork: "Cover picture", markers: "Markers", "cue sheet": "Cue sheet", "application data": "Application data",
  "attached file": "Attached file", AIGC: "AI label", "stream data": "Data inside the video", "stream note": "Note inside the video",
  "embedded image metadata": "Metadata in embedded images", "motion video": "Motion photo video", "private data": "Private data",
  "appended data": "Data after the picture", "compressed metadata": "Compressed metadata", "original JPEG data": "Data of the original JPEG", chapters: "Chapters",
  parameters: "Prompt and settings", prompt: "Prompt", workflow: "Workflow",
};
const groupOf = {
  __proto__: null,
  Artist: "people", CameraOwnerName: "people", Copyright: "people", creator: "people", rights: "people",
  Make: "device", Model: "device", BodySerialNumber: "device", LensModel: "device", LensSerialNumber: "device", HostComputer: "device",
  DateTime: "time", DateTimeOriginal: "time", DateTimeDigitized: "time", CreateDate: "time", ModifyDate: "time",
  Software: "software", CreatorTool: "software", docname: "software", "export-filename": "software", absref: "software", "editor data": "software",
  "data tracks": "other", artwork: "other", markers: "other", "cue sheet": "other", "application data": "other", "attached file": "other",
  Owner: "people", Account: "people", Contact: "people", Engineer: "people", "Encoded by": "people",
  Recorder: "device", "Recorder reference": "device", Place: "location", "Private data": "software", AIGC: "ai", "stream data": "other", "stream note": "other", "embedded image metadata": "other", "motion video": "other", "private data": "other", "appended data": "other",
  "compressed metadata": "other", "original JPEG data": "other", chapters: "other", "Track name": "text", "File name": "software",
  DigitalSourceType: "ai", parameters: "ai", prompt: "ai", workflow: "ai",
  postprocessing: "ai", extras: "ai", Dream: "ai", "SD:mode": "ai", StableDiffusionVersion: "ai", generation_time: "ai",
  "Model hash": "ai", Seed: "ai", seed: "ai", negative_prompt: "ai", sampler: "ai", steps: "ai", cfg_scale: "ai",
};
const groupTitles = {
  location: "Location", people: "People", device: "Device", time: "Dates", ai: "AI and origin", watermarks: "Watermarks",
  software: "Software", text: "Text and comments", other: "Other data",
};
const personal = new Set(["location", "people", "device", "time"]);

function degrees(value, positive, negative) {
  return `${Math.abs(value).toFixed(5)}°\u00a0${value < 0 ? negative : positive}`;
}

// EXIF writes 2024:05:18 16:30:00 in the camera's own time zone. XMP uses ISO 8601.
function dateText(value) {
  const m = /^(\d{4})[:-](\d\d)[:-](\d\d)[ T](\d\d):(\d\d)/.exec(value);
  if (!m) return value;
  const date = new Date(Date.UTC(m[1], m[2] - 1, m[3], m[4], m[5]));
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString(undefined, { dateStyle: "long", timeStyle: "short", timeZone: "UTC" });
}

function sourceType(value) {
  const name = String(value).split("/").pop();
  return {
    trainedAlgorithmicMedia: "Made by generative AI",
    compositeWithTrainedAlgorithmicMedia: "Edited or combined using generative AI",
    algorithmicMedia: "Made by software, without AI training data",
    digitalCapture: "Captured by a camera",
    digitalCreation: "Made by a person using software",
  }[name] ?? name;
}

// China requires a label on generated files. Kling writes its own. Suno also writes a plain comment.
function madeByAI({ name, value }) {
  return / AIGC$/.test(name) && /"Label"\s*:\s*"?1|^kling-ai$/.test(value) || /^Audio /.test(name) && /^made with suno\b/i.test(value);
}

// Credentials can state that a watermark was added. The word alone proves less:
// people also type it into prompts. Nothing here comes from the picture or sound.
function watermarks(report) {
  const found = new Map();
  for (const { action = "", description = "" } of report.actions ?? []) {
    const synthID = /synthid/i.test(description), visible = /\bvisible watermark/i.test(description);
    // "No visible watermark was added" is a mention, not a declaration.
    const declared = /\b(add|appl|embed|insert)/i.test(description) && !/\b(no|not|non|never|without|remov\w*)\b/i.test(description);
    if (synthID) found.set("SynthID", declared || found.get("SynthID") === true);
    if (visible) found.set("Visible watermark", declared || found.get("Visible watermark") === true);
    if (/^c2pa\.watermarked\b/.test(action) && !synthID && !visible) found.set("Invisible watermark", true);
  }
  if (report.synthid_mention && !found.has("SynthID")) found.set("SynthID", false);
  if (report.visible_watermark_mention && !found.has("Visible watermark")) found.set("Visible watermark", false);
  if (report.watermark_marker && !found.size) found.set("Watermark", false);
  if (report.soft_binding_marker) found.set("Link to a watermark or fingerprint", false);
  return [...found].map(([label, declared]) => ({ label, declared }));
}

function findings(report) {
  const groups = {};
  const add = (group, label, value, copy) => {
    const rows = (groups[group] ??= []);
    if (!rows.some((r) => r.label === label && r.value === value)) rows.push({ label, value, copy });
  };
  if (report.location) {
    const { latitude, longitude, altitude } = report.location;
    add("location", "Coordinates", `${degrees(latitude, "N", "S")}, ${degrees(longitude, "E", "W")}`, `${latitude}, ${longitude}`);
    if (altitude !== undefined) add("location", "Altitude", `${Math.round(altitude)} m`);
  } else if (report.gps) {
    add("location", "GPS data", "Present, but not readable");
  }
  for (const { name, value } of report.details ?? []) {
    const [source, ...rest] = name.split(" ");
    const key = rest.join(" ");
    if (/^Audio /.test(name) && madeByAI({ name, value }) && key !== "AIGC") add("ai", "Made with", value);
    else if (name === "ICC profile") add("other", "Colour profile", value);
    else if (key === "present" || value === "present") add(groupOf[key] ?? "other", labels[key] ?? name, "Present");
    else add(groupOf[key] ?? (source === "IPTC" ? "other" : "text"), labels[key] ?? (key || name), key === "DigitalSourceType" ? sourceType(value) : groupOf[key] === "time" ? dateText(value) : value);
  }
  for (const a of report.actions ?? []) {
    if (a.digital_source_type) add("ai", "Declared origin", sourceType(a.digital_source_type));
    if (a.software_agent) add("ai", "Made or edited with", a.software_agent);
  }
  for (const { label, declared } of watermarks(report)) add("watermarks", label, declared ? "The file says it has one" : "Mentioned in the metadata, so it may have one");
  if (report.c2pa_marker) add("ai", "Content Credentials", report.c2pa_manifest ? "Present" : "Present, but not readable");
  else if (report.provenance_reference) add("ai", "Content Credentials", "Stored elsewhere, linked from this file");
  if (report.orientation) add("other", "Rotation", "Stored");
  if (report.hdr_gain_map) add("other", "HDR brightness", "Stored");
  const blocks = [report.exif && "EXIF", report.xmp && "XMP"].filter(Boolean);
  if (blocks.length) add("other", "Metadata blocks", blocks.join(", "));
  return groups;
}

const count = (groups) => Object.values(groups).reduce((n, rows) => n + rows.length, 0);

function headline(item) {
  const { same, detectError } = item.result;
  if (detectError) return "Too much metadata to list";
  const total = count(item.found);
  if (!total) return same ? "No metadata found" : "Unidentified extra data found";
  if (same) return "No removable metadata found";
  const categories = Object.keys(item.found).length;
  if (item.result.report.details_truncated) return `More than ${plural(total, "metadata item")}`;
  return `${plural(total, "metadata item")} in ${categories} ${categories === 1 ? "category" : "categories"}`;
}

function overview(item) {
  const { same, detectError } = item.result;
  const saved = item.file.size - item.clean.size;
  if (detectError) return "The cleaned copy leaves it out.";
  if (count(item.found)) {
    if (same) return `The file holds only what it needs to ${item.kind === "audio file" ? "play" : "display"} correctly, so there is nothing to remove.`;
    const found = Object.keys(groupTitles).filter((k) => item.found[k]).map((k) => groupTitles[k]).join(", ");
    return `Found: ${found}. ${item.result.report.details_truncated ? "There is too much to list, so the rest is not shown. " : ""}${saved > 0 ? `Cleaning removes ${size(saved)} of data.` : "Cleaning overwrites the data in place, so the file size stays the same."}`;
  }
  if (!same) return "GoMetaWipe could not identify this data. The cleaned copy leaves it out.";
  if (item.kind === "audio file") return "GoMetaWipe cannot detect personal details in the sound.";
  if (item.kind === "video") return "GoMetaWipe cannot detect personal details in the picture or sound.";
  return "Nothing here looks personal.";
}

// Files

async function addFiles(files) {
  const added = [...files].map((file) => ({ id: nextID++, file, kind: fileKind(file), state: "waiting", view: "original", url: URL.createObjectURL(file) }));
  if (!added.length) return;
  const first = !items.length;
  items.push(...added);
  current = added[0];
  hideToast();
  if (first) {
    $("start").hidden = true;
    $("work").hidden = false;
    scrollTo(0, 0);
  }
  render();
  if (first) $("summary").focus({ preventScroll: true });
  else current.row.scrollIntoView({ block: "nearest", inline: "nearest" });
  await Promise.all(added.map(inspect));
  if (!added.some((item) => items.includes(item))) return; // the list was cleared meanwhile
  $("status").textContent = `${plural(added.length, kindOf(added))} checked. ${$("summary").textContent}`;
}

async function inspect(item) {
  try {
    const result = await engine.process(item.file, (percent) => {
      item.percent = percent;
      updateProgress(item);
    });
    if (!items.includes(item)) return;
    result.report ??= {}; // too much metadata to inspect
    item.found = findings(result.report);
    item.type = { jpeg: "image/jpeg", png: "image/png", webp: "image/webp", gif: "image/gif", svg: "image/svg+xml", heic: "image/heic", avif: "image/avif", jxl: "image/jxl", mov: "video/quicktime", mp4: "video/mp4",
      m4a: "audio/mp4", mp3: "audio/mpeg", flac: "audio/flac", wav: "audio/wav", ogg: "audio/ogg", aac: "audio/aac", aiff: "audio/aiff", webm: "video/webm", mkv: "video/x-matroska" }[result.remaining.format];
    item.kind = fileKind({ name: "", type: item.type });
    item.clean = result.clean instanceof Blob ? result.clean : new Blob([result.clean], { type: item.type });
    item.cleanURL = URL.createObjectURL(item.clean);
    delete result.clean; // the blob holds it now
    item.result = result;
    item.state = "done";
  } catch (error) {
    item.state = "failed";
    item.error = explain(item.file, error.message);
  }
  if (items.includes(item)) render(item);
}

function explain(file, message) {
  if (/expected JPEG/.test(message) && /\.(tiff?|dng|cr[23]|nef|arw|raf|orf|rw2)$/i.test(file.name)) return "GoMetaWipe cannot read this format. Export the image as JPEG or PNG first.";
  if (/expected JPEG/.test(message) && isVideo(file)) return "This is not a supported MOV, MP4, M4V, WebM or MKV video.";
  if (/expected JPEG/.test(message) && /^video\//.test(file.type)) return "GoMetaWipe cannot read this video format. Convert it to MP4 first.";
  if (/expected JPEG/.test(message) && fileKind(file) === "audio file") return "GoMetaWipe cannot read this audio format. Convert it to MP3, M4A, FLAC or WAV first.";
  if (/expected JPEG/.test(message)) return "This is not a supported image, video or audio file. If it is a photo in another format, export it as JPEG or PNG first.";
  if (/unexpected EOF|incomplete/i.test(message)) return "This file is incomplete or damaged. Try the original copy.";
  return `This file could not be cleaned: ${message.replace(/\.$/, "")}.`;
}

function release(item) {
  URL.revokeObjectURL(item.url);
  if (item.cleanURL) URL.revokeObjectURL(item.cleanURL);
}

function reset() {
  engine.clear();
  archive?.abort();
  items.forEach(release);
  items = [];
  current = null;
  // Leave nothing about the old files in the page.
  $("files").replaceChildren();
  $("detail").replaceChildren();
  $("paper").replaceChildren();
  $("summary").textContent = $("status").textContent = "";
  problem("");
  hideToast();
  $("work").hidden = true;
  $("start").hidden = false;
  $("drop").focus();
}

function remove(item) {
  if (item.state === "waiting") engine.clear(item.file);
  archive?.abort();
  const at = items.indexOf(item);
  release(item);
  items.splice(at, 1);
  toast(`${short(item.file.name)} removed from the list`);
  if (!items.length) return reset();
  current = items[Math.min(at, items.length - 1)];
  render();
  $("summary").focus();
}

// toast confirms an action. Problems stay on the page instead, in problem().
let toastTimer;
function toast(text, failed = false) {
  const box = $("toast");
  box.textContent = text;
  box.className = failed ? "show failed" : "show";
  clearTimeout(toastTimer);
  if (!failed) toastTimer = setTimeout(hideToast, 4000); // instructions stay until the next action
}

function hideToast() {
  clearTimeout(toastTimer);
  $("toast").className = $("toast").textContent = "";
}

function problem(text) {
  $("problem").textContent = text;
  $("problem").hidden = !text;
}

function short(name) {
  return name.length > 40 ? `${name.slice(0, 24)}…${name.slice(-12)}` : name;
}

function save(blob, name) {
  const url = URL.createObjectURL(blob);
  el("a", { href: url, download: name }).click();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

async function saveAll() {
  const button = $("all");
  archive = new AbortController();
  const done = items.filter((i) => i.clean);
  const kind = kindOf(done);
  button.disabled = true;
  try {
    const entries = done.map((item) => ({ name: cleanName(item.file.name), blob: item.clean }));
    const blob = await zip(entries, archive.signal);
    if (archive.signal.aborted) return;
    save(blob, "gometawipe.zip");
    toast(`Downloading ${entries.length} cleaned ${kind}s as a zip file`);
  } catch (error) {
    if (!archive.signal.aborted) problem(`The zip file could not be made: ${error.message.replace(/\.$/, "")}. Download the ${kind}s one at a time instead.`);
  } finally {
    archive = null;
    button.disabled = false;
  }
}

// Rendering

function render(changed) {
  const done = items.filter((i) => i.state === "done");
  const waiting = items.filter((i) => i.state === "waiting").length;
  const exposed = done.filter((i) => !i.result.same).length;
  const failed = items.length - done.length - waiting;
  const kind = kindOf(done.length ? done : items);
  $("files").setAttribute("aria-label", { image: "Images", video: "Videos", "audio file": "Audio files", file: "Files" }[kindOf(items)]);
  $("summary").textContent = waiting
    ? `Checking ${items.length - waiting + 1} of ${items.length}`
    : !done.length ? `No ${kind}s could be checked`
    : [exposed ? `${exposed} of ${plural(done.length, kind)} ${exposed === 1 ? "contains" : "contain"} removable metadata` : `Nothing to remove from ${plural(done.length, kind)}`, failed && `${failed} could not be read`].filter(Boolean).join(", ");
  $("all").hidden = waiting > 0 || done.length < 2;
  $("all").textContent = `Download ${done.length} cleaned ${kind}s`;
  document.querySelector(".bench").classList.toggle("single", items.length === 1);
  // Rows are kept and updated in place, so focus stays put while files finish.
  for (const item of changed ? [changed] : items) updateRow(item);
  if (!changed) $("files").replaceChildren(...items.map((i) => i.row));
  if (!changed || changed === current) renderDetail();
}

function updateRow(item) {
  if (!item.row) {
    item.note = el("small");
    item.button = el("button", { type: "button", onclick: () => select(item) },
      thumbnail(item), el("span", {}, el("b", { textContent: item.file.name, title: item.file.name }), item.note));
    item.row = el("li", {}, item.button);
  }
  const found = item.found && count(item.found);
  item.note.textContent = { waiting: "Checking", failed: "Could not be read", done: item.result?.same ? "Nothing to remove" : found ? plural(found, "metadata item") + (item.found.watermarks ? ", watermark" : "") : item.result?.detectError ? "Too much to list" : "Extra data found" }[item.state];
  item.note.className = item.result && !item.result.same ? "has" : "";
  if (item.state === "failed") item.button.firstChild.replaceWith(blank(item));
  if (item === current) item.button.setAttribute("aria-current", "true");
  else item.button.removeAttribute("aria-current");
}

// On a phone most removed rows start below the screen, so each one waits to be seen.
const wipes = new IntersectionObserver((entries) => {
  for (const { isIntersecting, target } of entries) {
    if (!isIntersecting) continue;
    target.classList.add("seen");
    wipes.unobserve(target);
  }
}, { threshold: 1 });

// Update in place, so the Cancel button keeps its focus.
function updateProgress(item) {
  if (item.percent) item.note.textContent = `Checking ${item.percent}%`;
  if (item !== current || !item.meter) return;
  if (item.percent) {
    item.meter.bar.setAttribute("aria-valuenow", item.percent);
    item.meter.bar.firstChild.style.transform = `scaleX(${item.percent / 100})`;
  }
  if (item.kind !== "image") item.meter.text.textContent = !item.percent ? "Getting ready" : item.percent < 100 ? `Reading the ${item.kind}, ${item.percent}%` : "Checking the cleaned copy";
}

function progress(item) {
  const bar = el("div", { className: "meter" }, el("span"));
  bar.setAttribute("role", "progressbar");
  bar.setAttribute("aria-label", `Checking this ${item.kind}`);
  item.meter = { bar, text: el("p") };
  updateProgress(item);
  return [bar, item.meter.text];
}

function select(item) {
  const last = current;
  current = item;
  hideToast();
  updateRow(last);
  updateRow(item);
  renderDetail();
}

// The file type stands in for a picture that cannot be shown.
function blank(item) {
  const type = /\.(\w{2,4})$/.exec(item.file.name)?.[1] ?? "";
  return el("span", { className: "blank", "aria-hidden": "true", textContent: type.toUpperCase() });
}

function thumbnail(item) {
  if (item.kind !== "image") return blank(item);
  const image = el("img", { src: item.url, alt: "", loading: "lazy", decoding: "async", onerror: () => image.replaceWith(blank(item)) });
  return image;
}

function copyButton(text, what) {
  return el("button", {
    type: "button", className: "quiet small", textContent: "Copy", "aria-label": `Copy ${what}`,
    onclick: async () => {
      try {
        await navigator.clipboard.writeText(text);
        toast(`${what[0].toUpperCase()}${what.slice(1)} copied`);
      } catch {
        toast("Copying was blocked by the browser. Select the text and copy it instead.", true);
      }
    },
  });
}

// Nothing contacts Google until the link in the dialog is followed.
function mapButton({ latitude, longitude }, kind) {
  return el("p", { className: "map" }, el("button", { type: "button", className: "quiet small", textContent: "Show on Google Maps", onclick: () => {
    $("leave-text").textContent = `Google Maps opens in a new tab, and Google receives the coordinates from this ${kind}. The ${kind} itself is not sent.`;
    $("map-link").href = `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(`${latitude},${longitude}`)}`;
    $("leave").showModal();
  } }));
}

function group(title, rows, className = "") {
  return el("section", { className: `group ${className}` },
    el("div", { className: "group-head" }, el("h3", { textContent: title }),
      className === "exposed" && el("span", { className: "tag", textContent: "Personal" }),
      className !== "hash" && rows.length > 0 && el("span", { className: "tally", textContent: plural(rows.length, "item") })),
    el("dl", {}, rows.map((r) => el("div", {}, el("dt", { textContent: r.label }), el("dd", {}, r.copy ? [el("span", { textContent: r.value }), copyButton(r.copy, r.label)] : r.value)))));
}

function renderDetail() {
  const item = current;
  const box = $("detail");
  if (item.state !== "done") {
    box.replaceChildren(el("div", { className: "verdict" },
      el("h2", { textContent: item.state === "waiting" ? `Checking this ${item.kind}` : "This file could not be read" }),
      el("p", { textContent: item.state === "waiting" ? item.file.name : item.error }),
      ...(item.state === "waiting" ? progress(item) : []),
      item.state === "waiting" && item.kind !== "image" && el("p", {}, el("button", { type: "button", className: "quiet", textContent: "Cancel", onclick: () => remove(item) })),
      item.state === "failed" && el("p", {}, el("button", { type: "button", className: "quiet", textContent: "Remove from list", onclick: () => remove(item) }))));
    return;
  }
  const reading = el("div", { className: "reading" });
  const video = item.kind === "video";
  const media = item.kind !== "image";
  const alt = `Preview of ${item.file.name}`;
  const fallback = el("p", { hidden: true });
  const preview = media
    ? el(video ? "video" : "audio", { controls: true, playsInline: true, preload: "metadata", "aria-label": alt,
      onerror: () => {
        preview.hidden = true;
        fallback.hidden = false;
        fallback.textContent = `This browser cannot play the ${item.kind}. You can still download it.`;
      },
      // A browser that cannot decode the picture, often HEVC, still plays the sound.
      onloadedmetadata: () => {
        if (!video || preview.videoWidth) return;
        preview.hidden = false;
        preview.classList.add("sound");
        fallback.hidden = false;
        fallback.textContent = "This browser can play the sound but not the picture. This is common with iPhone HEVC videos. Try another browser, or download the video.";
      },
      onresize: () => { // the picture size can arrive late
        if (!preview.videoWidth) return;
        preview.classList.remove("sound");
        fallback.hidden = true;
      } })
    : el("img", { alt, onerror: () => {
      preview.hidden = true;
      fallback.hidden = false;
      fallback.textContent = `This browser cannot show ${item.result.remaining.format.toUpperCase()} pictures. The cleaned copy still works in apps that can.`;
    } });
  const facts = el("p");
  const show = () => {
    const cleaned = item.view === "cleaned";
    preview.hidden = false;
    preview.classList.remove("sound");
    fallback.hidden = true;
    preview.src = cleaned ? item.cleanURL : item.url;
    facts.textContent = "";
    describe(item, facts, preview);
    const [verdict, ...rest] = (cleaned ? cleanedView(item) : originalView(item)).filter(Boolean);
    reading.replaceChildren(el("div", { className: "verdicts" }, verdict), ...rest);
    wipes.disconnect();
    reading.querySelectorAll(".removed dd").forEach((row) => wipes.observe(row));
  };
  if (!media) preview.addEventListener("load", () => describe(item, facts, preview));
  const option = (value, text) => el("label", {}, el("input", {
    type: "radio", name: "view", value, checked: item.view === value,
    onchange: () => { item.view = value; reading.classList.add("switched"); show(); },
  }), text);
  box.replaceChildren(
    el("div", { className: "picture" },
      el("div", { className: "frame" }, preview, fallback),
      el("div", {}, el("h2", { textContent: item.file.name }), facts),
      el("div", { className: "switch", role: "radiogroup", "aria-label": "Version shown" }, option("original", "Original"), option("cleaned", "Cleaned")),
      el("a", { className: "button", href: item.cleanURL, download: cleanName(item.file.name), textContent: `Download cleaned ${item.kind}`, onclick: () => toast(`Downloading ${short(cleanName(item.file.name))}`) }),
      el("div", { className: "actions" },
        !item.result.detectError && window.print && el("button", { type: "button", className: "quiet small", textContent: "Export PDF", onclick: () => exportPDF(item) }),
        !item.result.detectError && el("button", { type: "button", className: "quiet small", textContent: "Save JSON", onclick: () => {
          save(new Blob([JSON.stringify(item.result.report, null, 2)], { type: "application/json" }), `${item.file.name}.json`);
          toast("Downloading the report");
        } }),
        el("button", { type: "button", className: "quiet small", textContent: "Remove from list", onclick: () => remove(item) }),
        !item.result.detectError && item.result.report.location && el("p", { textContent: "The PDF and JSON include the location." }))),
    reading);
  show();
}

function describe(item, node, image) {
  const bytes = item.view === "cleaned" ? item.clean.size : item.file.size;
  const parts = [item.result.remaining.format === "svg" ? "SVG" : item.result.remaining.format.toUpperCase(), size(bytes)];
  if (image.naturalWidth && parts[0] !== "SVG") parts.splice(1, 0, `${image.naturalWidth} × ${image.naturalHeight}`);
  node.textContent = parts.join(", ");
}

function notices(item) {
  const list = [];
  if (item.result.remaining.hidden_video) list.push(`This ${item.kind} still contains trimmed parts. Anyone can recover them. Export it again in an editor to remove them.`);
  if (item.result.losesProfile && item.kind === "video") list.push("The cleaned copy loses its colour profile, so its colours may look different on some screens.");
  else if (item.result.losesProfile) list.push("The cleaned copy loses an unusual colour profile, so its colours may look different. Convert the original to sRGB first to keep them.");
  if (item.result.losesGainMap) list.push("The cleaned copy loses its HDR brightness data, so it may look less bright on some screens.");
  if (item.result.remaining.hdr_gain_map) list.push("The cleaned copy keeps a small greyscale copy of the picture for HDR brightness. If you blurred, covered or painted over something, it may still show what the edit hid.");
  const marks = watermarks(item.result.report);
  const place = item.kind === "audio file" ? "sound" : item.kind === "video" ? "picture or sound" : "picture";
  if (marks.some((m) => m.declared)) list.push(`This file says it has a watermark in the ${place}. It is still in the cleaned copy.`);
  else if (marks.length) list.push(`The metadata mentions a watermark or fingerprint. If the ${place} has one, it is still in the cleaned copy.`);
  if (item.result.embedded) list.push("This SVG has embedded images that GoMetaWipe could not clean.");
  return list.map((text) => el("p", { className: "notice", textContent: text }));
}

function originalView(item) {
  const { report } = item.result;
  const manifests = report.manifests ?? [];
  return [
    el("header", { className: "verdict" }, reportName("Original file"), el("h2", { textContent: headline(item) }), el("p", { textContent: overview(item) })),
    fingerprint(item.result.sha256),
    !item.result.detectError && checks(item),
    ...notices(item),
    ...Object.keys(groupTitles).filter((k) => item.found[k]).map((k) => {
      const section = group(groupTitles[k], item.found[k], personal.has(k) ? "exposed" : "");
      if (k === "location" && item.result.report.location) section.append(mapButton(item.result.report.location, item.kind));
      return section;
    }),
    ...(manifests.length ? [credentials(manifests)] : []),
  ];
}

function cleanedView(item) {
  const kept = findings(item.result.remaining);
  const marks = watermarks(item.result.report);
  const unchanged = item.kind === "audio file" ? "The sound has not changed." : item.kind === "video" ? "The picture and sound have not changed." : "The picture itself has not changed.";
  const lines = [];
  if (item.result.remaining.orientation) lines.push({ label: "Rotation", value: "So the photo displays the right way up" });
  if (item.result.remaining.color_profile) lines.push({ label: "Colour profile", value: `A generic ${item.result.remaining.color_profile} profile, so colours stay correct` });
  if (item.result.remaining.hdr_gain_map) lines.push({ label: "HDR brightness", value: "So bright areas still glow on HDR screens" });
  // Anything else still present is shown, never hidden.
  for (const [key, rows] of Object.entries(kept)) {
    for (const r of rows) if (key !== "other") lines.push(r);
  }
  const still = (r) => Object.values(kept).flat().some((k) => k.label === r.label && k.value === r.value);
  const gone = Object.keys(groupTitles).filter((k) => k !== "watermarks").map((k) => [k, (item.found[k] ?? []).filter((r) => !still(r))]).filter(([, rows]) => rows.length);
  return [
    el("header", { className: "verdict" }, reportName("Cleaned copy"),
      el("h2", { textContent: item.result.embedded ? "Images inside this SVG may still hold hidden data" : item.result.same ? "There was nothing to remove" : item.result.remaining.hdr_gain_map ? "Metadata removed, HDR map kept" : "Metadata removed" }),
      el("p", { textContent: item.result.embedded ? "GoMetaWipe cleaned the SVG itself, but could not read every image inside it. Clean those separately before sharing." : `${unchanged}${lines.length ? " The copy keeps only what it needs to display correctly." : ""} GoMetaWipe checked the copy and found nothing else to remove.` })),
    fingerprint(item.result.cleanSHA256),
    ...notices(item),
    ...(lines.length ? [group("Kept", lines)] : []),
    ...(marks.length ? [group(groupTitles.watermarks, marks.map((m) => ({ label: m.label, value: m.declared ? "Not removed" : "Mention removed" })))] : []),
    ...gone.map(([k, rows]) => group(groupTitles[k], rows.map((r) => ({ label: r.label, value: "Removed" })), "removed")),
  ];
}

function reportName(version) {
  return el("div", { className: "report-name" }, el("span", { textContent: "Metadata report" }), el("span", { textContent: version }));
}

// What was looked for, including what is absent. Absence covers only the metadata that was read.
function checkRows(item) {
  const g = item.found;
  const absent = item.result.report.details_truncated ? "None in the part listed" : "None found";
  const marks = watermarks(item.result.report);
  const mark = marks.some((m) => m.declared) ? "Declared in metadata" : marks.length ? "Mentioned in metadata" : "None declared";
  return [
    ...[["Location", g.location], ["People", g.people], ["Device", g.device], ["Dates", g.time], ["AI and origin", g.ai]].map(([label, rows]) => [label, rows ? "Found" : absent, rows]),
    ["Watermark", mark, marks.length > 0],
  ];
}

function checks(item) {
  return el("section", { className: "checks" }, el("h3", { textContent: "Checks" }),
    el("ul", {}, checkRows(item).map(([label, text, found]) => el("li", { className: found ? "found" : "" }, el("span", { textContent: label }), el("b", { textContent: text })))));
}

function fingerprint(sha256) {
  return group("File", [{ label: "SHA-256", value: sha256, copy: sha256 }], "hash");
}

// Content Credentials

function credentialRows(manifests) {
  const active = manifests.find((m) => m.active) ?? {}; // absent when the file holds too many to read
  return [
    ["Signed by", [active.signer, active.signer_org && `(${active.signer_org})`].filter(Boolean).join(" ")],
    ["Certificate issuer", active.issuer],
    ["Signed on", active.signed_at && new Date(active.signed_at).toLocaleDateString(undefined, { dateStyle: "long" })],
    ["Algorithm", active.algorithm],
    ["Software", active.generator],
    ["Title", active.title],
    ["Earlier versions", manifests.length > 1 && String(manifests.length - 1)],
  ].filter(([, value]) => value).map(([label, value]) => ({ label, value }));
}

function credentials(manifests) {
  const rows = credentialRows(manifests);
  const section = group("Content Credentials", rows);
  if (!rows.length) section.append(el("p", { textContent: "The current signer could not be read. Any earlier records are listed below." }));
  section.append(el("p", { textContent: "This is what the file claims. GoMetaWipe does not check whether the signature is valid or the signer is trusted." }));

  const json = JSON.stringify(manifests, null, 2);
  const tree = el("div", { className: "tree" }, manifests.map((m) => branch(m.label, m, m === manifests.find((x) => x.active))));
  const raw = el("pre", { className: "raw", textContent: json, hidden: true, tabIndex: 0 });
  const search = el("input", { type: "search", placeholder: "Search the credentials", "aria-label": "Search the credentials", oninput: () => {
    filter(tree, search.value);
    none.textContent = [...tree.children].every((n) => n.hidden) ? "No matches" : "";
  } });
  const none = el("p", { role: "status" });
  const toggle = el("button", {
    type: "button", className: "quiet small", textContent: "Show JSON",
    onclick: () => {
      raw.hidden = !raw.hidden;
      tree.hidden = search.hidden = !raw.hidden;
      toggle.textContent = raw.hidden ? "Show JSON" : "Show tree";
    },
  });
  section.append(el("div", { className: "tree-tools" }, search, toggle, copyButton(json, "credentials as JSON")), none, tree, raw);
  return section;
}

function branch(key, value, open = false) {
  if (value === null || typeof value !== "object") {
    return el("div", { className: "leaf" }, el("span", { className: "key", textContent: `${key}: ` }), String(value));
  }
  const entries = Object.entries(value);
  const node = el("details", { open }, el("summary", { textContent: Array.isArray(value) ? `${key} (${entries.length})` : key }));
  // Large manifests stay fast because a branch is only built when it opens or is searched.
  node.build = () => {
    if (node.built) return;
    node.built = true;
    node.append(...entries.map(([k, v]) => branch(v && typeof v === "object" && v.label ? v.label : k, v)));
  };
  if (open) node.build();
  node.addEventListener("toggle", () => node.open && node.build());
  return node;
}

function filter(tree, text) {
  const query = text.trim().toLowerCase();
  const visit = (node) => {
    if (node.tagName !== "DETAILS") {
      node.hidden = query !== "" && !node.textContent.toLowerCase().includes(query);
      return !node.hidden;
    }
    if (query) node.build();
    const own = node.firstChild.textContent.toLowerCase().includes(query);
    let inside = false;
    for (const child of [...node.children].slice(1)) inside = visit(child) || inside;
    if (query && own && !inside) for (const child of [...node.children].slice(1)) child.hidden = false;
    node.hidden = query !== "" && !own && !inside;
    if (query) node.open = inside;
    return !node.hidden;
  };
  [...tree.children].forEach(visit);
}

// PDF export

// The cleaned copy is shown, because a PDF can store the bytes of the picture it is given.
async function picture(item) {
  if (item.kind === "image") {
    const image = el("img", { src: item.cleanURL, alt: `Picture in ${item.file.name}` });
    try {
      await image.decode();
      return image;
    } catch { /* the browser cannot show this format */ }
  }
  const svg = (tag, props, ...children) => {
    const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [key, value] of Object.entries(props)) node.setAttribute(key, value);
    node.append(...children);
    return node;
  };
  const symbol = { image: "M20 62 38 40 50 54 58 46 76 62ZM62 34a5 5 0 1 0 .1 0Z", video: "M38 32 66 48 38 64Z", "audio file": "M24 42h5v12h-5ZM35 34h5v28h-5ZM46 28h5v40h-5ZM57 36h5v24h-5ZM68 43h5v10h-5Z" }[item.kind];
  const type = item.result.report.format.toUpperCase();
  return el("figure", {},
    svg("svg", { viewBox: "0 0 96 120", "aria-hidden": "true" },
      svg("path", { d: "M8 4H66L88 26V116H8Z", fill: "#eef2f4", stroke: "#475963", "stroke-width": 2 }),
      svg("path", { d: "M66 4V26H88", fill: "none", stroke: "#475963", "stroke-width": 2 }),
      svg("path", { d: symbol, fill: "#005f78" }),
      svg("text", { x: 48, y: 98, "text-anchor": "middle", "font-size": 17, "font-weight": 700, fill: "#101a21" }, type)),
    el("figcaption", { textContent: `${type} ${item.kind}, ${size(item.file.size)}` }));
}

// The browser's own print window makes the PDF from a paper version of the report.
const logo = el("img", { className: "logo", src: "wordmark-print.svg", alt: "GoMetaWipe" }); // loaded early, so it works offline

const pageTitle = document.title;

async function exportPDF(item) {
  const [cover] = await Promise.all([picture(item), logo.decode().catch(() => {})]);
  if (item !== current) return;
  const { result, file } = item;
  const kept = Object.values(findings(result.remaining)).flat();
  const outcome = (r) => {
    // Cleaning rebuilds these, so the copy can hold a new one. An image inside an SVG
    // can too, but the report on the copy does not say so.
    const rebuilt = r.label === "Colour profile" || r.label === "Metadata blocks";
    if (!result.same && rebuilt && (result.report.format === "svg" || kept.some((k) => k.label === r.label))) {
      return r.label === "Colour profile" ? "Generic profile at most" : "Only what is needed to display correctly";
    }
    return kept.some((k) => k.label === r.label && k.value === r.value) ? "Kept" : "Removed";
  };
  const marks = new Map(watermarks(result.report).map((m) => [m.label, m.declared ? "Not removed" : "Mention removed"]));
  const table = (head, rows) => el("table", {},
    el("thead", {}, el("tr", {}, head.map((text) => el("th", { scope: "col", textContent: text })))),
    el("tbody", {}, rows.flatMap(splitRow).map(([label, ...cells]) => el("tr", {}, el("th", { scope: "row", textContent: label }), cells.map((text) => el("td", { textContent: text }))))));
  const section = (title, ...content) => el("section", {}, el("h2", { textContent: title }), ...content);
  const sections = () => Object.keys(groupTitles).filter((k) => item.found[k]).map((k) => section(groupTitles[k],
    table(["Detail", "Original", "Cleaned copy"], item.found[k].map((r) => [r.label, r.value, k === "watermarks" ? marks.get(r.label) : outcome(r)]))));
  const checked = checkRows(item).map(([label, text]) => [label,
    label === "Watermark" && marks.size ? `${text}: ${[...marks].map(([name, outcome]) => `${name} (${outcome.toLowerCase()})`).join(", ")}` : text]);
  const signed = credentialRows(result.report.manifests ?? []);
  const notes = notices(item);
  document.body.classList.add("exporting");
  paginate(file.name, () => [
    el("div", { className: "title" }, el("h1", { textContent: "File Analysis Report" }), el("p", { className: "name", textContent: file.name }), el("p", { textContent: `${headline(item)}. ${overview(item)}` })),
    cover,
    section("Files", table(["", "Original", "Cleaned copy"], [
      ["Type", result.report.format.toUpperCase(), result.remaining.format.toUpperCase()],
      ...(cover.naturalWidth ? [["Dimensions", ...Array(2).fill(`${cover.naturalWidth} × ${cover.naturalHeight} pixels`)]] : []),
      ["Size", ...[file.size, item.clean.size].map((n) => `${size(n)} (${n.toLocaleString()} bytes)`)],
      ["SHA-256", result.sha256, result.cleanSHA256],
    ])),
    section("Checks", table(["Check", "Result", "Check", "Result"], [0, 1, 2].map((i) => [...checked[i], ...checked[i + 3]]))),
    ...sections(),
    ...(Object.keys(groupTitles).some((k) => item.found[k]) ? [] : [section("Findings", el("p", { textContent: "No metadata that GoMetaWipe can name was found." }))]),
    ...(signed.length ? [section("Content Credentials", table(["Detail", "What the file claims"], signed.map((r) => [r.label, r.value])), el("p", { textContent: "GoMetaWipe did not check whether the signature is valid or the signer is trusted." }))] : []),
    section("Notes", el("div", {}, ...notes,
      el("p", { textContent: `This report from GoMetaWipe ${document.querySelector("[data-version]").textContent} covers metadata only, not what the picture or sound contains.` }))),
  ]);
  document.title = `${file.name} analysis report`; // browsers suggest this as the file name
  // iPhones can still be drawing the pages after "afterprint", so there the next action tidies up.
  const done = new AbortController();
  const events = CSS.supports("-webkit-touch-callout", "none") ? ["pointerdown", "keydown", "pagehide"] : ["afterprint", "pointerdown", "keydown", "pagehide"];
  for (const type of events) addEventListener(type, () => {
    done.abort();
    document.title = pageTitle;
    document.body.classList.remove("exporting");
    $("paper").replaceChildren();
  }, { capture: true, signal: done.signal });
  window.print();
}

// A row must fit on one sheet, so long values continue in further rows.
function splitRow([label, ...cells]) {
  const parts = cells.map((text) => String(text).match(/(?:[^\n]{0,40}\n?){1,14}/gu).filter(Boolean));
  const count = Math.max(1, ...parts.map((p) => p.length));
  return Array.from({ length: count }, (_, i) => [i ? `${label} (continued)` : label, ...parts.map((p) => p[i] ?? "")]);
}

// A last page with little on it looks like a mistake, so a tighter layout is tried first.
// Laying out takes blocks apart, so each try needs new ones.
function paginate(name, blocks) {
  const paper = $("paper");
  paper.classList.remove("tight");
  const { count, used } = layOut(name, blocks());
  if (count === 1 || used > .3) return;
  paper.classList.add("tight");
  if (layOut(name, blocks()).count < count) return;
  paper.classList.remove("tight");
  layOut(name, blocks());
}

// Not every browser can print its own page numbers, so the report is laid out on sheets here.
// It returns the number of sheets and how much of the last one is used.
function layOut(name, blocks) {
  const paper = $("paper");
  const date = new Date().toLocaleDateString(undefined, { dateStyle: "long" });
  const sheets = [];
  let body;
  const start = () => {
    body = el("div", { className: "sheet-body" });
    const number = el("span");
    sheets.push(number);
    paper.append(el("section", { className: "sheet" },
      el("header", {}, logo.cloneNode(), el("span", { textContent: name })),
      body,
      el("footer", {}, el("span", { textContent: `GoMetaWipe Report, ${date}` }), number)));
  };
  const full = () => body.scrollHeight > body.clientHeight + 1;
  // Moves a block that does not fit to a new sheet, unless it is alone on this one.
  const place = (node) => {
    body.append(node);
    if (!full() || body.children.length === 1) return;
    start();
    body.append(node);
  };
  paper.replaceChildren();
  start();
  for (const block of blocks) {
    if (block.tagName !== "SECTION") { place(block); continue; }
    const [heading, ...rest] = block.children;
    for (const [i, node] of rest.entries()) {
      const rows = node.tagName === "TABLE" ? [...node.tBodies[0].rows] : [];
      rows.slice(1).forEach((row) => row.remove());
      // The heading stays with the first row or paragraph below it.
      place(i ? node : el("div", {}, heading, node));
      let table = node;
      for (const row of rows.slice(1)) {
        table.tBodies[0].append(row);
        if (!full()) continue;
        row.remove();
        table = el("table", {}, node.tHead.cloneNode(true), el("tbody", {}, row));
        start();
        body.append(el("h2", { textContent: `${heading.textContent} (continued)` }), table);
      }
    }
  }
  sheets.forEach((node, i) => { node.textContent = `Page ${i + 1} of ${sheets.length}`; });
  const area = body.getBoundingClientRect();
  return { count: sheets.length, used: (body.lastElementChild.getBoundingClientRect().bottom - area.top) / area.height };
}

// Page events

function showTheme() {
  const dark = document.documentElement.dataset.theme
    ? document.documentElement.dataset.theme === "dark"
    : matchMedia("(prefers-color-scheme: dark)").matches;
  $("theme").textContent = dark ? "Light theme" : "Dark theme";
  return dark;
}
try {
  const saved = localStorage.getItem("theme");
  if (saved) document.documentElement.dataset.theme = saved;
} catch { /* storage can be blocked, and the system theme still applies */ }
showTheme();
$("theme").addEventListener("click", () => {
  const theme = showTheme() ? "light" : "dark";
  document.documentElement.dataset.theme = theme;
  showTheme();
  try { localStorage.setItem("theme", theme); } catch { /* see above */ }
});

// Never cover the control that is about to get focus.
addEventListener("keydown", (event) => { if (event.key === "Tab" || event.key === "Escape") hideToast(); });
addEventListener("pointerdown", hideToast);
for (const id of ["stay", "map-link"]) $(id).addEventListener("click", () => $("leave").close());
$("leave").addEventListener("close", () => $("map-link").removeAttribute("href")); // forget the location
for (const id of ["drop", "add"]) $(id).addEventListener("click", () => $("picker").click());
$("picker").addEventListener("change", (event) => {
  addFiles(event.target.files);
  event.target.value = "";
});
$("reset").addEventListener("click", reset);
$("all").addEventListener("click", saveAll);
for (const button of document.querySelectorAll("[data-sample]")) {
  button.addEventListener("click", async () => {
    const name = button.dataset.sample;
    if (button.busy) return;
    button.busy = true;
    problem("");
    try {
      const response = await fetch(`samples/${name}`);
      if (!response.ok) throw new Error(String(response.status));
      await addFiles([new File([await response.blob()], name)]);
    } catch {
      problem("The sample could not be loaded. Check your connection and try again.");
    } finally {
      button.busy = false;
    }
  });
}

let depth = 0;
const dragsFiles = (event) => event.dataTransfer?.types.includes("Files");
addEventListener("dragenter", (event) => {
  if (!dragsFiles(event)) return;
  depth++;
  $("curtain").hidden = false;
});
addEventListener("dragleave", (event) => {
  if (!dragsFiles(event)) return;
  depth = Math.max(0, depth - 1);
  $("curtain").hidden = depth === 0;
});
addEventListener("dragover", (event) => dragsFiles(event) && event.preventDefault());
addEventListener("drop", (event) => {
  if (!dragsFiles(event)) return;
  event.preventDefault();
  depth = 0;
  $("curtain").hidden = true;
  addFiles(event.dataTransfer.files);
});
addEventListener("paste", (event) => {
  if (event.clipboardData?.files.length) addFiles(event.clipboardData.files);
});
