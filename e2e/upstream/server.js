// A stand-in for the app doorman sits in front of (Seerr in real life).
//   GET /api/echo  JSON describing the request it received, headers included
//   GET anything   an HTML page showing the path, so tests can see they got through
//   /ws upgrade    a websocket that sends "hello from upstream"
"use strict";
const http = require("http");
const crypto = require("crypto");

const escape = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

const server = http.createServer((req, res) => {
  if (req.url.startsWith("/api/echo")) {
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ method: req.method, url: req.url, headers: req.headers }));
    return;
  }
  res.setHeader("Content-Type", "text/html; charset=utf-8");
  res.end(`<!doctype html><title>Fake app</title><h1>Fake app</h1><p id="path">${escape(req.url)}</p>`);
});

server.on("upgrade", (req, socket) => {
  const accept = crypto
    .createHash("sha1")
    .update(req.headers["sec-websocket-key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")
    .digest("base64");
  socket.write(
    "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
      `Sec-WebSocket-Accept: ${accept}\r\n\r\n`,
  );
  const msg = Buffer.from("hello from upstream");
  socket.write(Buffer.concat([Buffer.from([0x81, msg.length]), msg])); // one unmasked text frame
  socket.on("data", () => {});
  socket.on("error", () => {});
});

server.listen(3000, () => console.log("fake upstream listening on :3000"));
