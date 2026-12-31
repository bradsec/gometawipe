import { readFile } from "node:fs/promises";
import { test, expect, file, upload, button, download } from "./fixtures.js";

function chunk(kind, ...parts) {
  const body = Buffer.concat(parts.map((p) => Buffer.from(p)));
  const head = Buffer.from(kind + "0000", "latin1");
  head.writeUInt32LE(body.length, 4);
  return Buffer.concat([head, body, Buffer.alloc(body.length % 2)]);
}

const format = chunk("fmt ", [1, 0, 1, 0, 0x40, 0x1f, 0, 0, 0x80, 0x3e, 0, 0, 2, 0, 16, 0]);
const sound = chunk("data", Buffer.alloc(8000));
const clean = chunk("RIFF", "WAVE", format, sound);
const wav = (...tags) => chunk("RIFF", "WAVE", format, sound, ...tags);
const info = (...tags) => chunk("LIST", "INFO", ...tags);

test.beforeEach(async ({ page }) => { await page.goto("./"); });

test("audio shows its report, plays and downloads clean", async ({ page }) => {
  const source = wav(info(chunk("IART", "Private Person"), chunk("ICMT", "made with suno; id=123")));
  await upload(page, file("song.wav", source, "audio/wav"));
  const detail = page.locator("#detail");
  await expect(detail.locator(".checks .found", { hasText: "People" })).toBeVisible();
  await expect(detail.getByText("Private Person", { exact: true })).toBeVisible();
  await expect(detail.getByRole("heading", { name: "AI and origin" })).toBeVisible();
  const player = detail.locator("audio");
  await expect(player).toBeVisible();
  await expect.poll(() => player.evaluate((a) => a.duration)).toBeCloseTo(0.5);
  await detail.locator(".switch").getByText("Cleaned").click();
  await expect(detail).toContainText("The sound has not changed.");
  await expect.poll(() => player.evaluate((a) => a.duration)).toBeCloseTo(0.5);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  const result = await download(page, detail.getByRole("link", { name: "Download cleaned audio file" }));
  expect(result.suggestedFilename()).toBe("song_clean.wav");
  expect(await readFile(await result.path())).toEqual(clean);
});

test("an AI label is explained", async ({ page }) => {
  await upload(page, file("song.wav", wav(chunk("AIGC", '{"Label":"1","ContentProducer":"X"}')), "audio/wav"));
  await expect(page.locator(".checks .found", { hasText: "AI and origin" })).toBeVisible();
  await expect(page.locator("#detail dt", { hasText: "AI label" })).toBeVisible();
});

test("a failed preview still allows the download", async ({ page }) => {
  await upload(page, file("song.wav", wav(), "audio/wav"));
  await expect(page.getByRole("heading", { name: "No metadata found" })).toBeVisible();
  await page.locator("#detail audio").dispatchEvent("error");
  await expect(page.locator("#detail .frame")).toContainText("cannot play the audio file");
  await expect(page.getByRole("link", { name: "Download cleaned audio file" })).toBeVisible();
});

test("an unsupported audio format is named as audio", async ({ page }) => {
  await upload(page, file("song.wma", Buffer.from("not supported"), "audio/x-ms-wma"));
  await expect(page.locator("#detail")).toContainText("cannot read this audio format");
});

test("audio and images share a batch", async ({ page }) => {
  await upload(page, [file("song.wav", wav(info(chunk("INAM", "Title"))), "audio/wav"), file("photo.jpg")]);
  await expect(button(page, "Download 2 cleaned files")).toBeVisible();
});

test("the audio example plays and shows how it was made", async ({ page }) => {
  await button(page, "Open audio").click();
  const detail = page.locator("#detail");
  await expect(detail.locator(".checks .found", { hasText: "People" })).toBeVisible();
  for (const text of ["Sample Artist", "Gentle music box melody, slow and warm, no vocals", "Made by generative AI"]) {
    await expect(detail.getByText(text, { exact: true })).toBeVisible();
  }
  await expect.poll(() => detail.locator("audio").evaluate((a) => a.duration)).toBeCloseTo(2.8);
  await detail.locator(".switch").getByText("Cleaned").click();
  await expect(detail.getByRole("heading", { name: "Metadata removed" })).toBeVisible();
});

test("a file with the wrong name is still read", async ({ page }) => {
  await upload(page, file("picture.wav", undefined, "audio/wav"));
  await expect(page.locator("#detail")).toContainText("Apple");
});

test("FLAC is read in slices and downloads clean", async ({ page }) => {
  const info = Buffer.concat([Buffer.from([0, 0, 0, 34]), Buffer.alloc(34)]);
  const sound = Buffer.from("fff8190800ba00000030b2", "hex"); // one frame of silence
  const cover = Buffer.concat([Buffer.from([0x86, 0, 0, 5]), Buffer.from("COVER")]);
  await upload(page, file("song.flac", Buffer.concat([Buffer.from("fLaC"), info, cover, sound]), "audio/flac"));
  const detail = page.locator("#detail");
  await expect(detail.locator("dt", { hasText: "Cover picture" })).toBeVisible();
  const result = await download(page, detail.getByRole("link", { name: "Download cleaned audio file" }));
  info[0] = 0x80;
  expect(await readFile(await result.path())).toEqual(Buffer.concat([Buffer.from("fLaC"), info, sound]));
});
