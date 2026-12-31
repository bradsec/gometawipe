const table = Uint32Array.from({ length: 256 }, (_, n) => {
  for (let i = 0; i < 8; i++) n = (n >>> 1) ^ ((n & 1) ? 0xedb88320 : 0);
  return n;
});

async function crc32(blob, signal) {
  let crc = -1;
  for await (const bytes of blob.stream()) {
    signal.throwIfAborted();
    for (let i = 0; i < bytes.length; i++) crc = table[(crc ^ bytes[i]) & 255] ^ (crc >>> 8);
  }
  return ~crc;
}

export async function zip(entries, signal) {
  if (entries.length > 65535) throw new Error("Too many files for a ZIP archive.");
  const encoder = new TextEncoder();
  const used = new Set(); // lower case, because Windows and macOS ignore case
  const next = new Map();
  const files = [];
  const directory = [];
  let offset = 0;
  let size = 0;
  for (const { name, blob } of entries) {
    const base = name.replace(/[/\\\0]/g, "_").replace(/^\.{0,2}$/, "_");
    let unique = base;
    if (used.has(base.toLowerCase())) {
      const dot = base.lastIndexOf(".");
      const split = dot > 0 ? dot : base.length;
      let n = next.get(base.toLowerCase()) ?? 2;
      do {
        unique = base.slice(0, split) + ` (${n++})` + base.slice(split);
      } while (used.has(unique.toLowerCase()));
      next.set(base.toLowerCase(), n);
    }
    used.add(unique.toLowerCase());
    const filename = encoder.encode(unique);
    if (filename.length > 65535) throw new Error("A file name is too long.");
    if (offset + size + blob.size + 2 * filename.length + 76 + 22 >= 0xffffffff) {
      throw new Error("The ZIP archive must be smaller than 4 GB.");
    }

    const local = new DataView(new ArrayBuffer(30));
    local.setUint32(0, 0x04034b50, true);
    local.setUint16(4, 20, true);
    local.setUint16(6, 0x800, true);
    local.setUint16(12, 33, true); // 1980-01-01
    local.setUint32(18, blob.size, true);
    local.setUint32(22, blob.size, true);
    local.setUint16(26, filename.length, true);
    files.push(local, filename, blob);

    const central = new DataView(new ArrayBuffer(46));
    central.setUint32(0, 0x02014b50, true);
    central.setUint16(4, 20, true);
    new Uint8Array(central.buffer, 6, 26).set(new Uint8Array(local.buffer, 4));
    central.setUint32(42, offset, true);
    directory.push(central, filename);
    offset += 30 + filename.length + blob.size;
    size += 46 + filename.length;
  }

  // Check the ZIP32 limits before reading any file contents.
  for (let i = 0; i < entries.length; i++) {
    const crc = await crc32(entries[i].blob, signal);
    files[3 * i].setUint32(14, crc, true);
    directory[2 * i].setUint32(16, crc, true);
  }

  const end = new DataView(new ArrayBuffer(22));
  end.setUint32(0, 0x06054b50, true);
  end.setUint16(8, entries.length, true);
  end.setUint16(10, entries.length, true);
  end.setUint32(12, size, true);
  end.setUint32(16, offset, true);
  return new Blob([...files, ...directory, end], { type: "application/zip" });
}
