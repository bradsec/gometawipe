async function download(name) {
  const response = await fetch(new URL(name, import.meta.url));
  if (!response.ok) throw new Error(`${name}: ${response.status}`);
  return response;
}

async function compile() {
  const response = await download("gometawipe.wasm");
  return response.headers.get("Content-Type")?.toLowerCase() === "application/wasm"
    ? WebAssembly.compileStreaming(response)
    : WebAssembly.compile(await response.arrayBuffer());
}

// The page keeps the processor, so replacing a worker needs no connection.
let parts;
function load() {
  parts ??= Promise.all([
    ...["wasm_exec.js", "worker.js"].map(async name => (await download(name)).text()),
    compile(),
  ]).catch(error => {
    parts = null; // the next image tries again
    throw error;
  });
  return parts;
}

// A blob worker inherits the page's Content-Security-Policy. One loaded from a URL does not.
async function startWorker() {
  const [runtime, script, module] = await load();
  const url = URL.createObjectURL(new Blob([runtime, "\n", script], { type: "text/javascript" }));
  try {
    const worker = new Worker(url);
    worker.postMessage(module);
    return worker;
  } finally {
    URL.revokeObjectURL(url);
  }
}

const kinds = { image: "image", video: "video", audio: "audio file" };

export function kindOf(file) {
  if (/\.(mov|mp4|m4v|webm|mkv)$/i.test(file.name)) return kinds.video;
  if (/\.(mp3|m4a|m4b|flac|wav|ogg|oga|opus|aac|aiff?|aifc|wma|amr)$/i.test(file.name)) return kinds.audio;
  return kinds[file.type.split("/")[0]] ?? kinds.image;
}

// These files are read in slices, so they can be larger than memory.
function streams(file) {
  return isVideo(file) || /\.(m4a|m4b|wav|flac|aiff?|aifc)$/i.test(file.name) || /^audio\/(mp4|x-m4a|m4a|wav|x-wav|wave|vnd\.wave|flac|x-flac|aiff|x-aiff)$/i.test(file.type);
}

export function isVideo(file) {
  return /\.(mov|mp4|m4v|webm|mkv)$/i.test(file.name) || /^video\/(quicktime|mp4|x-m4v|m4v|mov|webm|x-matroska|matroska)$/i.test(file.type);
}

export class Engine {
  #worker;
  #queue = [];
  #current;

  // prepare downloads the processor before the first image needs it.
  prepare() {
    load().catch(() => {}); // process reports the failure if it persists
  }

  // progress receives whole percentages while a file is read in slices.
  process(file, progress) {
    const stream = streams(file);
    if (stream && file.size > 2 ** 31) {
      return Promise.reject(new Error(`This ${kindOf(file)} is larger than 2 GB`));
    }
    if (!stream && file.size > 128 * 1024 * 1024) {
      return Promise.reject(new Error("This file is larger than 128 MB"));
    }
    return new Promise((resolve, reject) => {
      this.#queue.push({ file, stream, kind: kindOf(file), progress, resolve, reject });
      this.#next();
    });
  }

  // Omit file to abandon the whole batch.
  clear(file) {
    const jobs = this.#queue.filter(job => !file || job.file === file);
    this.#queue = this.#queue.filter(job => file && job.file !== file);
    if (this.#current && (!file || this.#current.file === file)) {
      jobs.push(this.#current);
      this.#current = null;
      this.#stop();
    }
    for (const job of jobs) job.reject(new Error("Cancelled"));
    this.#next();
  }

  async #next() {
    if (this.#current || !this.#queue.length) return;
    const job = this.#current = this.#queue.shift();
    const fail = error => this.#current === job && this.#finish({ error });
    let buffer;
    try {
      buffer = job.stream ? job.file : await job.file.arrayBuffer();
    } catch {
      return fail("Could not read this file. Try adding the original again");
    }
    if (this.#current !== job) return;
    if (!this.#worker) {
      let worker;
      try {
        worker = await startWorker();
      } catch {
        return fail(`The ${job.kind} processor could not be loaded. Check your connection, then add the ${job.kind} again`);
      }
      if (this.#current !== job) return worker.terminate();
      this.#worker = worker;
      worker.onerror = worker.onmessageerror = () => this.#failed();
      worker.onmessage = ({ data }) => {
        if (data.fatal) this.#failed();
        else if (data.progress) this.#current?.progress?.(data.progress);
        else this.#finish(data);
      };
    }
    if (this.#current === job) this.#worker.postMessage(buffer, job.stream ? [] : [buffer]);
  }

  #finish(result) {
    const job = this.#current;
    this.#current = null;
    if (!job) return;
    if (result.error) job.reject(new Error(result.error));
    else job.resolve(result);
    this.#next();
  }

  #failed() {
    this.#stop();
    const kind = this.#current?.kind ?? "file";
    this.#finish({ error: `The ${kind} processor stopped. It may have run out of memory. Close other tabs and try one ${kind} at a time` });
  }

  #stop() {
    if (!this.#worker) return;
    this.#worker.onerror = this.#worker.onmessageerror = this.#worker.onmessage = null;
    this.#worker.terminate();
    this.#worker = null;
  }
}
