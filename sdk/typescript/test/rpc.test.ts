import { test } from "node:test";
import assert from "node:assert/strict";
import { access, readFile, realpath, rm } from "node:fs/promises";
import { join } from "node:path";
import {
  MoteProcessError,
  MoteRPCError,
  type ApprovalRequest,
  type AskRequest,
  type MoteEvent,
} from "../src/index.js";
import { MoteRpcClient } from "../src/rpc.js";
import { createModelServer, makeHome, startRpc } from "./helpers.js";

test("RPC lifecycle: capabilities, sessions, models, history, audit, export, delete", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  const rpc = await startRpc(tmp.home);
  try {
    const caps = await rpc.initialize();
    assert.equal(caps.name, "mote");
    assert.equal(caps.protocol_version, 1);
    assert.ok(caps.features.includes("audit.stream"));

    const doctor = await rpc.doctor();
    assert.ok(doctor.active_tools > 0);
    assert.equal(doctor.workspace, await realpath(tmp.home));

    const session = await rpc.createSession("rpc session");
    assert.ok(session.id);
    const sessions = await rpc.listSessions();
    assert.ok(sessions.some((item) => item.id === session.id));
    const renamed = await rpc.renameSession(session.id, "renamed");
    assert.equal(renamed.title, "renamed");

    const models = await rpc.modelsList(session.id);
    assert.equal(models.active.provider, "deepseek");
    assert.equal(models.active.model, "deepseek-flash");
    assert.ok(Array.isArray(await rpc.listSkills()));
    assert.ok(Array.isArray(await rpc.listPlugins()));
    assert.ok(Array.isArray(await rpc.mcpStatus()));

    assert.equal(await rpc.setMode(session.id, "auto"), "auto");
    assert.ok(await rpc.setEffort(session.id, "low"));

    const emptyHistory = await rpc.getHistory(session.id);
    assert.deepEqual(emptyHistory.messages, []);

    const events: MoteEvent[] = [];
    const result = await rpc.runTurn(session.id, "hello", {
      onEvent: (event) => {
        events.push(event);
      },
    });
    assert.equal(result.session_id, session.id);
    assert.ok(result.trace.stop_reason);
    assert.ok(events.some((event) => event.type === "text_delta" && event.payload?.text === "ok"));
    assert.ok(events.some((event) => event.type === "done"));

    const history = await rpc.getHistory(session.id);
    assert.ok(history.messages.some((message) => message.role === "assistant" && message.content === "ok"));
    const state = await rpc.getState(session.id);
    assert.equal(state.busy, false);
    const replay = await rpc.sessionEvents(session.id, 0);
    assert.ok(Array.isArray(replay.events));
    const usage = await rpc.sessionUsage(session.id);
    assert.ok(usage.turns >= 1);
    const audit = await rpc.auditList({ sessionId: session.id });
    assert.ok(Array.isArray(audit));
    const exported = await rpc.exportSession(session.id, "markdown");
    assert.ok(exported.content.includes("hello"));

    assert.equal(await rpc.deleteSession(session.id), true);
    assert.equal((await rpc.listSessions()).some((item) => item.id === session.id), false);
  } finally {
    await rpc.close();
    await model.close();
    await tmp.cleanup();
  }
});

test("RPC approvals, questions, and concurrent turn event routing", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  const rpc = await startRpc(tmp.home);
  try {
    const allowed = await rpc.createSession("allow");
    let approval: ApprovalRequest | undefined;
    const okEvents: MoteEvent[] = [];
    const ok = await rpc.runTurn(allowed.id, "write", {
      onEvent: (event) => {
        okEvents.push(event);
      },
      onApproval: (request) => {
        approval = request;
        return { approved: true, always_allow: false, reason: "rpc test" };
      },
    });
    assert.ok(ok.trace.turn_id);
    assert.ok(approval);
    assert.equal(approval?.tool_name, "write_file");
    assert.equal(approval?.risk_level, "write");
    assert.equal(approval?.session_id, allowed.id);
    assert.ok(okEvents.some((event) => event.type === "tool_call_result"));
    assert.equal(await readFile(join(tmp.home, "out.txt"), "utf8"), "ok");

    await rm(join(tmp.home, "out.txt"));
    const denied = await rpc.createSession("deny");
    await rpc.runTurn(denied.id, "write", { onApproval: () => false });
    await assert.rejects(access(join(tmp.home, "out.txt")));

    const asked = await rpc.createSession("ask");
    let question: AskRequest | undefined;
    const askEvents: MoteEvent[] = [];
    await rpc.runTurn(asked.id, "ask", {
      onEvent: (event) => {
        askEvents.push(event);
      },
      onAsk: (request) => {
        question = request;
        return "blue";
      },
    });
    assert.ok(question);
    assert.equal(question?.question, "Pick a color");
    assert.deepEqual(question?.options, ["red", "blue"]);
    assert.ok(
      askEvents.some(
        (event) => event.type === "text_delta" && event.payload?.text === "answered",
      ),
    );

    const left = await rpc.createSession("left");
    const right = await rpc.createSession("right");
    const leftEvents: MoteEvent[] = [];
    const rightEvents: MoteEvent[] = [];
    const [leftRun, rightRun] = await Promise.all([
      rpc.runTurn(left.id, "hello", {
        onEvent: (event) => {
          leftEvents.push(event);
        },
      }),
      rpc.runTurn(right.id, "hello", {
        onEvent: (event) => {
          rightEvents.push(event);
        },
      }),
    ]);
    assert.equal(leftRun.session_id, left.id);
    assert.equal(rightRun.session_id, right.id);
    assert.ok(leftEvents.length > 0);
    assert.ok(rightEvents.length > 0);
    assert.ok(leftEvents.every((event) => event.session_id === left.id));
    assert.ok(rightEvents.every((event) => event.session_id === right.id));
  } finally {
    await rpc.close();
    await model.close();
    await tmp.cleanup();
  }
});

test("RPC errors are typed and closed clients reject calls", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  const rpc = await startRpc(tmp.home);
  try {
    await assert.rejects(
      () => rpc.call("does.not.exist"),
      (error: unknown) => {
        assert.ok(error instanceof MoteRPCError);
        assert.equal(error.rpcCode, -32000);
        assert.match(error.message, /unknown method/);
        return true;
      },
    );
  } finally {
    await rpc.close();
  }
  try {
    await assert.rejects(() => rpc.doctor(), (error: unknown) => {
      assert.ok(error instanceof MoteProcessError);
      return true;
    });
    await rpc.close(); // idempotent
  } finally {
    await model.close();
    await tmp.cleanup();
  }
});

test("RPC timeout and abort reject pending calls cleanly", async () => {
  const model = await createModelServer();
  const tmp = await makeHome(model.url);
  const rpc: MoteRpcClient = await startRpc(tmp.home);
  try {
    await assert.rejects(
      () => rpc.call("doctor", {}, { timeoutMs: 0.001 }),
      /timed out/,
    );
    const controller = new AbortController();
    controller.abort(new Error("cancelled by caller"));
    await assert.rejects(
      () => rpc.call("doctor", {}, { signal: controller.signal }),
      /cancelled by caller/,
    );
    const doctor = await rpc.doctor();
    assert.ok(doctor.active_tools > 0);
  } finally {
    await rpc.close();
    await model.close();
    await tmp.cleanup();
  }
});
