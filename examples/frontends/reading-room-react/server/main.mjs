import { createServer } from "node:http";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { pathToFileURL } from "node:url";
import { loadServerPage, renderServerPage, origin, PublicAPIError, ReaderQueryError } from "./render.mjs";

export async function createReaderServer(cmsOrigin) {
  const base = origin(cmsOrigin);
  const css = await readFile(new URL("../public/reader.css", import.meta.url));
  return createServer(async (request, response) => {
    response.setHeader("X-Content-Type-Options", "nosniff");
    response.setHeader("Referrer-Policy", "no-referrer");
    response.setHeader("X-Robots-Tag", "noindex");
    response.setHeader("Cache-Control", "no-store");
    const send = (status, body, type = "text/plain; charset=utf-8") => {
      response.statusCode = status; response.setHeader("Content-Type", type);
      response.end(request.method === "HEAD" ? undefined : body);
    };
    if (request.method !== "GET" && request.method !== "HEAD") { response.setHeader("Allow", "GET, HEAD"); send(405, "Method not allowed"); return; }
    const cancelled = new AbortController();
    response.on("close", () => { if (!response.writableEnded) cancelled.abort(); });
    const signal = AbortSignal.any([cancelled.signal, AbortSignal.timeout(15000)]);
    try {
      if (!request.url?.startsWith("/") || request.url.startsWith("//") || request.url.length > 8192) { send(400, "Invalid reader request"); return; }
      const url = new URL(request.url, "http://reader.invalid");
      if (url.pathname === "/reader.css" && !url.search) { send(200, css, "text/css; charset=utf-8"); return; }
      if (url.pathname !== "/") { send(404, "Page not found"); return; }
      const model = await loadServerPage(base, url.search, signal);
      const html = renderServerPage(model);
      if (Buffer.byteLength(html) > 16 * 1024 * 1024) throw new Error("Reader response too large");
      response.setHeader("Content-Language", model.locale);
      if (model.cacheable) {
        response.setHeader("Cache-Control", "no-cache");
        const etag = '"' + createHash("sha256").update(html).digest("hex") + '"';
        response.setHeader("ETag", etag);
        const condition = request.headers["if-none-match"];
        if (typeof condition === "string" && condition.split(",").some(value => value.trim().replace(/^W\//, "") === etag || value.trim() === "*")) {
          response.writeHead(304); response.end(); return;
        }
      }
      send(200, html, "text/html; charset=utf-8");
    } catch (error) {
      if (response.destroyed) return;
      response.removeHeader("ETag"); response.setHeader("Cache-Control", "no-store");
      const status = error instanceof ReaderQueryError ? 400 : error instanceof PublicAPIError && [400, 403, 404, 429].includes(error.status) ? error.status : 503;
      send(status, status === 400 ? "Invalid reader request. Start again from the reader home page." : status === 404 ? "This publication is no longer available." : "The reader could not load the current public page. Try again.");
    }
  });
}
if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const port = Number(process.env.PRESSPROUT_READER_PORT || "3000");
  if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error("Invalid reader port");
  const server = await createReaderServer(process.env.PRESSPROUT_PUBLIC_ORIGIN);
  server.listen(port, "127.0.0.1", () => process.stdout.write("Reader: http://127.0.0.1:" + port + "/\n"));
}
