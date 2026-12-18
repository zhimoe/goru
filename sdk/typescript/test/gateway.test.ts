import { test } from "node:test";
import assert from "node:assert/strict";
import {
  MoteGatewayClient,
  MoteHTTPError,
  type ApprovalRequest,
  type GatewayWorkspace,
  type MoteEvent,
} from "../src/index.js";

interface RecordedCall {
  method: string;
  path: string;
  headers: Headers;
  body: unknown;
  rawBody?: Uint8Array;
}

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

const encoder = new TextEncoder();

function eventFrame(event: Record<string, unknown>): Uint8Array {
  return encoder.encode(`id: ${String(event.seq)}\nevent: ${String(event.type)}\ndata: ${JSON.stringify(event)}\n\n`);
}

void test("gateway client: auth, workspace lifecycle, streaming run with approval proxy, and signed files", async () => {
  const calls: RecordedCall[] = [];
  let sseController: ReadableStreamDefaultController<Uint8Array> | undefined;
  let turnFinished = false;
  let storedUpload: { name: string; size: number; sha256: string } | undefined;
  const fileBytes = encoder.encode("cloud file");

  const fakeFetch: typeof fetch = async (input, init) => {
    const url = new URL(String(input));
    const method = (init?.method ?? "GET").toUpperCase();
    const headers = new Headers(init?.headers as HeadersInit | undefined);
    let body: unknown;
    let rawBody: Uint8Array | undefined;
    if (typeof init?.body === "string") {
      try {
        body = JSON.parse(init.body);
      } catch {
        body = init.body;
      }
    } else if (init?.body instanceof Uint8Array) {
      rawBody = init.body;
      body = rawBody;
    }
    calls.push({ method, path: url.pathname, headers, body, ...(rawBody ? { rawBody } : {}) });

    switch (`${method} ${url.pathname}`) {
      case "POST /api/auth/register":
        return jsonResponse(
          {
            token: "gw-token",
            user: { id: "u1", email: "ada@example.com", name: "Ada", created_at: "2026-12-16T00:00:00Z" },
            memberships: [{ user_id: "u1", tenant_id: "t1", role: "owner", tenant_name: "Acme" }],
          },
          201,
        );
      case "GET /api/auth/me":
        return jsonResponse({
          user: { id: "u1", email: "ada@example.com", created_at: "2026-12-16T00:00:00Z" },
          memberships: [],
        });
      case "POST /api/auth/logout":
        return jsonResponse({ ok: true });
      case "GET /api/tenants/t1/workspaces":
        return jsonResponse({ workspaces: [workspace] });
      case "POST /api/tenants/t1/workspaces":
        return jsonResponse(workspace, 201);
      case "GET /api/workspaces/w1/usage":
        return jsonResponse({
          workspace_id: "w1",
          sessions: 1,
          storage_bytes: 10,
          daily_prompts: 2,
          day: "2026-12-16",
          quotas: { max_sessions: 50 },
        });
      case "GET /api/workspaces/w1":
        return jsonResponse(workspace);
      case "GET /api/workspaces/w1/sessions":
        return jsonResponse({ sessions: [] });
      case "POST /api/workspaces/w1/sessions":
        return jsonResponse(session, 201);
      case "GET /api/workspaces/w1/sessions/s1/state":
        return jsonResponse({ busy: false, last_seq: 3, pending_approvals: [], pending_asks: [] });
      case "POST /api/workspaces/w1/sessions/s1/fork":
        assert.deepEqual(body, { message_id: "m1", title: "branch" });
        return jsonResponse({ ...session, id: "s2", title: "branch" }, 201);
      case "POST /api/workspaces/w1/sessions/s1/prompt":
        return jsonResponse(
          {
            session_id: "s1",
            trace: { turn_id: "turn-1", session_id: "s1", stop_reason: "", steps: 0, usage: {} },
          },
          202,
        );
      case "GET /api/workspaces/w1/sessions/s1/runs/turn-1":
        return jsonResponse({
          turn_id: "turn-1",
          session_id: "s1",
          status: turnFinished ? "finished" : "running",
          ...(turnFinished ? { stop_reason: "stop" } : {}),
          created_at: "2026-12-16T00:00:00Z",
        });
      case "GET /api/workspaces/w1/sessions/s1/events": {
        const stream = new ReadableStream<Uint8Array>({
          start(controller) {
            sseController = controller;
            controller.enqueue(
              eventFrame({
                seq: 4,
                session_id: "s1",
                turn_id: "turn-1",
                timestamp: "2026-12-16T00:00:00Z",
                type: "turn_start",
                payload: { provider: "deepseek", model: "deepseek-flash" },
              }),
            );
            controller.enqueue(
              eventFrame({
                seq: 5,
                session_id: "s1",
                turn_id: "turn-1",
                timestamp: "2026-12-16T00:00:00Z",
                type: "approval_required",
                payload: {
                  approval_id: "appr-1",
                  tool_name: "write_file",
                  risk_level: "write",
                  summary: "write out.txt",
                  args: { path: "out.txt" },
                },
              }),
            );
          },
        });
        return new Response(stream, {
          status: 200,
          headers: { "Content-Type": "text/event-stream" },
        });
      }
      case "POST /api/workspaces/w1/approvals/appr-1": {
        const decision = body as { approved?: boolean };
        assert.equal(decision.approved, true);
        sseController?.enqueue(
          eventFrame({
            seq: 6,
            session_id: "s1",
            turn_id: "turn-1",
            timestamp: "2026-12-16T00:00:00Z",
            type: "approval_resolved",
            payload: { approval_id: "appr-1", approved: true, always: false },
          }),
        );
        sseController?.enqueue(
          eventFrame({
            seq: 7,
            session_id: "s1",
            turn_id: "turn-1",
            timestamp: "2026-12-16T00:00:00Z",
            type: "text_delta",
            payload: { text: "hi" },
          }),
        );
        sseController?.enqueue(
          eventFrame({
            seq: 8,
            session_id: "s1",
            turn_id: "turn-1",
            timestamp: "2026-12-16T00:00:00Z",
            type: "done",
            payload: {
              stop_reason: "stop",
              steps: 1,
              duration_ms: 12,
              usage: { input_tokens: 1, output_tokens: 2 },
            },
          }),
        );
        turnFinished = true;
        sseController?.close();
        return jsonResponse({ ok: true });
      }
      case "GET /api/workspaces/w1/sessions/s1/messages":
        return jsonResponse({
          messages: [
            { id: "m1", session_id: "s1", role: "assistant", content: "hi", created_at: "2026-12-16T00:00:00Z" },
          ],
          last_seq: 8,
        });
      case "GET /api/workspaces/w1/sessions/s1/traces":
        return jsonResponse({
          traces: [
            {
              turn_id: "turn-1",
              session_id: "s1",
              provider: "deepseek",
              model: "deepseek-flash",
              user_input: "write",
              steps: 1,
              usage: { input_tokens: 1, output_tokens: 2 },
              stop_reason: "stop",
              started_at: "2026-12-16T00:00:00Z",
              finished_at: "2026-12-16T00:00:01Z",
              duration_ms: 12,
            },
          ],
        });
      case "POST /api/workspaces/w1/sessions/s1/uploads/init": {
        const request = body as { name: string; size: number; sha256: string };
        storedUpload = request;
        return jsonResponse(
          { id: "f1", upload_url: "/api/object-upload/sig-put", expires_in: 600, max_bytes: request.size },
          201,
        );
      }
      case "PUT /api/object-upload/sig-put": {
        assert.equal(headers.get("authorization"), null, "signed upload must not send the bearer token");
        assert.ok(storedUpload);
        assert.equal(rawBody?.byteLength, storedUpload?.size);
        return jsonResponse({ id: "f1", size: storedUpload?.size, sha256: storedUpload?.sha256, status: "stored" });
      }
      case "POST /api/workspaces/w1/sessions/s1/uploads/f1/complete":
        return jsonResponse(
          {
            id: "f1",
            workspace_id: "w1",
            session_id: "s1",
            name: storedUpload?.name,
            kind: "input",
            size: storedUpload?.size,
            sha256: storedUpload?.sha256,
            status: "complete",
            created_at: "2026-12-16T00:00:00Z",
          },
          201,
        );
      case "POST /api/workspaces/w1/files/f1/download-url":
        return jsonResponse({ url: "/api/object-download/sig-get", expires_in: 600 });
      case "GET /api/object-download/sig-get":
        assert.equal(headers.get("authorization"), null, "signed download must not send the bearer token");
        return new Response(fileBytes, { status: 200, headers: { "Content-Type": "application/octet-stream" } });
      case "GET /api/workspaces/missing":
        return jsonResponse({ code: "not_found", error: "workspace not found" }, 404);
      default:
        return jsonResponse({ code: "unexpected_route", error: `unexpected ${method} ${url.pathname}` }, 500);
    }
  };

  const workspace: GatewayWorkspace = {
    id: "w1",
    tenant_id: "t1",
    name: "acme",
    status: "ready",
    quotas: { max_sessions: 50 },
    created_at: "2026-12-16T00:00:00Z",
    updated_at: "2026-12-16T00:00:00Z",
  };
  const session = {
    id: "s1",
    title: "cloud",
    workspace: "/workspace",
    provider: "deepseek",
    model: "deepseek-flash",
    created_at: "2026-12-16T00:00:00Z",
    updated_at: "2026-12-16T00:00:00Z",
  };
  const client = new MoteGatewayClient({ baseUrl: "http://gw.test", fetch: fakeFetch });
  const auth = await client.register({
    email: "ada@example.com",
    password: "correct horse battery",
    name: "Ada",
    tenantName: "Acme",
  });
  assert.equal(auth.token, "gw-token");
  assert.equal(client.token, "gw-token");
  assert.equal((await client.me()).user.email, "ada@example.com");

  const created = await client.createWorkspace("t1", { name: "acme" });
  assert.equal(created.id, "w1");
  assert.equal((await client.listWorkspaces("t1")).length, 1);
  const usage = await client.usage("w1");
  assert.equal(usage.sessions, 1);
  assert.equal((await client.getWorkspace("w1")).name, "acme");

  const sessionResult = await client.createSession("w1", { title: "cloud" });
  assert.equal(sessionResult.id, "s1");
  const branch = await client.forkSession("w1", "s1", { messageId: "m1", title: "branch" });
  assert.equal(branch.id, "s2");

  const approvals: ApprovalRequest[] = [];
  const events: MoteEvent[] = [];
  const result = await client.run("w1", "s1", "write", {
    idempotencyKey: "idem-1",
    onEvent: (event) => {
      events.push(event);
    },
    onApproval: (request) => {
      approvals.push(request);
      return true;
    },
  });
  assert.equal(approvals.length, 1);
  assert.equal(approvals[0]?.tool_name, "write_file");
  assert.equal(approvals[0]?.session_id, "s1");
  assert.equal(result.text, "hi");
  assert.equal(result.stopReason, "stop");
  assert.equal(result.steps, 1);
  assert.equal(result.trace?.turn_id, "turn-1");
  assert.ok(events.some((event) => event.type === "approval_required"));
  assert.ok(events.some((event) => event.type === "done"));

  const promptCall = calls.find(
    (call) => call.method === "POST" && call.path === "/api/workspaces/w1/sessions/s1/prompt",
  );
  assert.equal(promptCall?.headers.get("authorization"), "Bearer gw-token");
  assert.equal(promptCall?.headers.get("idempotency-key"), "idem-1");
  const eventsCall = calls.find((call) => call.path === "/api/workspaces/w1/sessions/s1/events");
  assert.equal(eventsCall?.headers.get("last-event-id"), "3");
  const approveCall = calls.find((call) => call.path === "/api/workspaces/w1/approvals/appr-1");
  assert.ok(approveCall);

  const record = await client.uploadSigned("w1", "s1", "doc.txt", fileBytes);
  assert.equal(record.id, "f1");
  assert.equal(record.status, "complete");
  assert.equal(record.size, fileBytes.byteLength);
  assert.equal(record.sha256.length, 64);
  assert.ok(calls.some((call) => call.method === "PUT" && call.path === "/api/object-upload/sig-put"));

  const download = await client.downloadUrl("w1", "f1");
  assert.deepEqual(await client.downloadSigned(download.url), fileBytes);

  await assert.rejects(
    () => client.getWorkspace("missing"),
    (error: unknown) => {
      assert.ok(error instanceof MoteHTTPError);
      assert.equal(error.status, 404);
      assert.equal(error.code, "not_found");
      assert.equal(error.serverMessage, "workspace not found");
      return true;
    },
  );

  await client.logout();
  assert.equal(client.token, "");
});
