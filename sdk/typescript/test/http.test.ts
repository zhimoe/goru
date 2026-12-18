import { test } from "node:test";
import assert from "node:assert/strict";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { access, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { MoteClient, MoteHTTPError, type ApprovalRequest, type AskRequest, type MoteEvent } from "../src/index.js";
import { createModelServer, freePort, makeHome, startServe, until } from "./helpers.js";

void test("run streams text, assembles trace, and caps expose metadata", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  const serve = await startServe(tmp.home);
  try {
    const session = await serve.client.createSession({ title: "streaming" });
    const seen: MoteEvent[] = [];
    const result = await serve.client.run(session.id, "hello", {
      onEvent: (event) => {
        seen.push(event);
      },
    });
    assert.equal(result.sessionId, session.id);
    assert.equal(result.text, "ok");
    assert.equal(result.stopReason, "stop");
    assert.ok(result.trace, "persisted trace should be attached");
    assert.equal(result.trace?.turn_id, result.turnId);
    assert.ok(result.trace?.stop_reason);
    assert.ok(seen.some((event) => event.type === "turn_start"));
    assert.ok(seen.some((event) => event.type === "text_delta"));
    assert.ok(seen.some((event) => event.type === "done"));
    assert.ok(result.events.length >= 3);

    const caps = await serve.client.capabilities();
    assert.equal(caps.name, "mote");
    assert.equal(caps.protocol_version, 1);
    assert.ok(caps.features.includes("streaming"));
    assert.ok(caps.features.includes("files.artifacts"));

    const models = await serve.client.models(session.id);
    assert.equal(models.active.provider, "deepseek");
    assert.equal(models.active.model, "deepseek-flash");
    assert.ok(models.providers.some((provider) => provider.id === "deepseek"));

    const doctor = await serve.client.doctor();
    assert.equal(doctor.files_enabled, true);
    assert.ok(doctor.active_tools > 0);
    assert.equal(await serve.client.readyz(), true);
    assert.equal((await serve.client.health()).status, "ok");
  } finally {
    await serve.stop();
    await model.close();
    await tmp.cleanup();
  }
});

void test("approval callbacks allow and deny write_file; ask callbacks answer questions", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  const serve = await startServe(tmp.home);
  try {
    const allowed = await serve.client.createSession({ title: "allow" });
    let approval: ApprovalRequest | undefined;
    const okResult = await serve.client.run(allowed.id, "write", {
      onApproval: (request) => {
        approval = request;
        return { approved: true, reason: "sdk test" };
      },
    });
    assert.ok(approval);
    assert.equal(approval?.tool_name, "write_file");
    assert.equal(approval?.risk_level, "write");
    assert.ok((approval?.summary ?? "").length > 0);
    assert.equal(approval?.session_id, allowed.id);
    assert.equal(okResult.text, "ok");
    const writeCall = okResult.toolCalls.find((call) => call.toolName === "write_file");
    assert.ok(writeCall);
    assert.equal(writeCall?.isError, false);
    assert.equal(await readFile(join(tmp.home, "out.txt"), "utf8"), "ok");

    await rm(join(tmp.home, "out.txt"));
    const denied = await serve.client.createSession({ title: "deny" });
    const denyResult = await serve.client.run(denied.id, "write", {
      onApproval: () => false,
    });
    const deniedCall = denyResult.toolCalls.find((call) => call.toolName === "write_file");
    assert.ok(deniedCall);
    assert.equal(deniedCall?.isError, true);
    await assert.rejects(access(join(tmp.home, "out.txt")));

    const asked = await serve.client.createSession({ title: "ask" });
    let question: AskRequest | undefined;
    const askResult = await serve.client.run(asked.id, "ask", {
      onAsk: (request) => {
        question = request;
        return { answer: "blue" };
      },
    });
    assert.ok(question);
    assert.equal(question?.question, "Pick a color");
    assert.deepEqual(question?.options, ["red", "blue"]);
    assert.equal(askResult.text, "answered");
  } finally {
    await serve.stop();
    await model.close();
    await tmp.cleanup();
  }
});

void test("queueing, withdrawing, manual approval, and waitForTurn", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  const serve = await startServe(tmp.home);
  try {
    const client = serve.client;
    const session = await client.createSession({ title: "queue" });
    const initial = await client.getState(session.id);

    const first = await client.prompt(session.id, "write", { wait: false });
    const pending = await until(async () => {
      const state = await client.getState(session.id);
      return state.pending_approvals.find((event) => event.payload?.approval_id);
    });
    const approvalId = pending.payload?.approval_id;
    assert.ok(approvalId);

    const queued = await client.prompt(session.id, "hello", { wait: false, queueMode: "enqueue" });
    const dropped = await client.prompt(session.id, "drop", { wait: false, queueMode: "enqueue" });
    assert.equal(await client.withdraw(session.id, dropped.trace.turn_id), true);
    const queue = await client.queue(session.id);
    assert.deepEqual(
      queue.followup.map((item) => item.id),
      [queued.trace.turn_id],
    );

    await client.approve(approvalId, { approved: false, reason: "queue test" });
    const firstRun = await client.waitForTurn(session.id, first.trace.turn_id);
    assert.equal(firstRun.status, "finished");
    const queuedRun = await client.waitForTurn(session.id, queued.trace.turn_id);
    assert.equal(queuedRun.status, "finished");
    await assert.rejects(access(join(tmp.home, "out.txt")));

    // Replay events from the captured cursor: the queued turn finished event is present.
    const replayed: MoteEvent[] = [];
    for await (const event of client.streamEvents(session.id, {
      lastEventId: initial.last_seq,
    })) {
      replayed.push(event);
      if (event.type === "done" && event.turn_id === queued.trace.turn_id) break;
    }
    assert.ok(replayed.some((event) => event.type === "done" && event.turn_id === queued.trace.turn_id));
    assert.ok(replayed.some((event) => event.type === "approval_required"));

    // Low-level wait=true surfaces engine failures as HTTP errors.
    const failing = await client.createSession({ title: "fail" });
    await assert.rejects(
      () => client.prompt(failing.id, "fail", { wait: true }),
      (error: unknown) => {
        assert.ok(error instanceof MoteHTTPError);
        assert.equal(error.status, 500);
        assert.ok(error.serverMessage.length > 0);
        return true;
      },
    );
  } finally {
    await serve.stop();
    await model.close();
    await tmp.cleanup();
  }
});

void test("session management, files, artifacts, and restart persistence", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  let serve = await startServe(tmp.home);
  try {
    const client = serve.client;
    const session = await client.createSession({ title: "files" });
    const artifact = await client.upload(session.id, "测试 +.csv", new Uint8Array([0, 1, 2, 255]));
    assert.equal(artifact.name, "测试 +.csv");
    assert.equal(artifact.kind, "input");
    assert.equal(artifact.sha256.length, 64);
    assert.deepEqual(await client.download(session.id, artifact.id), new Uint8Array([0, 1, 2, 255]));

    const result = await client.run(session.id, "hello");
    assert.equal(result.text, "ok");
    const messages = await client.getMessages(session.id);
    assert.ok(messages.messages.some((message) => message.role === "user"));
    assert.ok(messages.messages.some((message) => message.role === "assistant"));
    assert.ok((await client.getTraces(session.id)).length >= 1);
    const renamed = await client.renameSession(session.id, "renamed session");
    assert.equal(renamed.title, "renamed session");
    const usage = await client.getUsage(session.id);
    assert.ok(usage.turns >= 1);
    const exported = await client.exportSession(session.id, "markdown");
    assert.ok(exported.content.includes("hello"));
    const hits = await client.searchSessions("hello");
    assert.ok(hits.some((hit) => hit.session_id === session.id));
    const sessions = await client.listSessions();
    assert.ok(sessions.some((item) => item.id === session.id));

    const beforeRestart = await client.artifacts(session.id);
    assert.equal(beforeRestart.length, 1);
    await serve.stop();
    serve = await startServe(tmp.home);
    const afterRestart = await serve.client.artifacts(session.id);
    assert.deepEqual(afterRestart, beforeRestart);
    assert.deepEqual(await serve.client.download(session.id, artifact.id), new Uint8Array([0, 1, 2, 255]));
    await serve.client.deleteSession(session.id);
    assert.equal(
      (await serve.client.listSessions()).some((item) => item.id === session.id),
      false,
    );
  } finally {
    await serve.stop();
    await model.close();
    await tmp.cleanup();
  }
});

void test("streamEvents resumes with Last-Event-ID and reconnects with backoff", async () => {
  let connections = 0;
  let lastEventHeader: string | undefined;
  const server = createServer((req: IncomingMessage, res: ServerResponse) => {
    connections += 1;
    lastEventHeader = req.headers["last-event-id"] as string | undefined;
    assert.equal(req.headers.authorization, "Bearer secret");
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const seq = connections;
    const event = {
      seq,
      session_id: "s1",
      timestamp: "2026-12-16T00:00:00Z",
      type: seq === 1 ? "text_delta" : "done",
      payload: seq === 1 ? { text: "a" } : { stop_reason: "stop" },
    };
    res.write(`id: ${seq}\nevent: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
    res.end();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  try {
    const client = new MoteClient({
      baseUrl: `http://127.0.0.1:${address.port}`,
      token: "secret",
    });
    const events: MoteEvent[] = [];
    const reconnects: number[] = [];
    for await (const event of client.streamEvents("s1", {
      lastEventId: 0,
      reconnect: {
        attempts: 2,
        baseDelayMs: 5,
        maxDelayMs: 10,
        onReconnect: (info) => reconnects.push(info.attempt),
      },
    })) {
      events.push(event);
      if (event.type === "done") break;
    }
    assert.equal(connections, 2);
    assert.equal(lastEventHeader, "1");
    assert.deepEqual(
      events.map((event) => event.seq),
      [1, 2],
    );
    assert.deepEqual(reconnects, [1]);
  } finally {
    await new Promise<void>((resolve) => {
      server.close(() => resolve());
      server.closeAllConnections?.();
    });
  }
});

void test("HTTP errors carry status, code, server message, and request id", async () => {
  const port = await freePort();
  const server = createServer((_req: IncomingMessage, res: ServerResponse) => {
    res.writeHead(409, {
      "Content-Type": "application/json",
      "X-Request-ID": "req-123",
    });
    res.end(JSON.stringify({ error: "session is busy", code: "busy" }));
  });
  await new Promise<void>((resolve) => server.listen(port, "127.0.0.1", resolve));
  try {
    const client = new MoteClient({ baseUrl: `http://127.0.0.1:${port}` });
    await assert.rejects(
      () => client.createSession({ title: "x" }),
      (error: unknown) => {
        assert.ok(error instanceof MoteHTTPError);
        assert.equal(error.status, 409);
        assert.equal(error.serverMessage, "session is busy");
        assert.equal(error.code, "busy");
        assert.equal(error.requestId, "req-123");
        return true;
      },
    );
  } finally {
    await new Promise<void>((resolve) => {
      server.close(() => resolve());
      server.closeAllConnections?.();
    });
  }
});
