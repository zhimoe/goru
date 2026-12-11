// Example Goru JS Plugin: Git Guard + Effort Estimator + /guard command
// Copy to ~/.config/goru/plugins/ or <workspace>/.goru/plugins/ (then run `goru trust`).

goru.log("git_guard plugin initializing");

// 1. Register a read-only business/engineering tool
goru.registerTool({
  name: "estimate_story_points",
  description: "Estimate agile story points from file count and complexity (low|medium|high).",
  riskLevel: "read",
  parameters: {
    type: "object",
    properties: {
      files: { type: "integer", description: "Number of files to change" },
      complexity: { type: "string", enum: ["low", "medium", "high"] }
    },
    required: ["files"]
  },
  execute: function (args) {
    const files = Number(args.files || 1);
    const mult = args.complexity === "high" ? 3 : args.complexity === "medium" ? 2 : 1;
    const raw = Math.max(1, Math.round(files * mult * 0.5));
    const fib = [1, 2, 3, 5, 8, 13, 21];
    let points = fib[fib.length - 1];
    for (let i = 0; i < fib.length; i++) {
      if (raw <= fib[i]) {
        points = fib[i];
        break;
      }
    }
    return { files: files, complexity: args.complexity || "low", story_points: points };
  }
});

// 2. Register a security policy hook to block force pushes and destructive resets
goru.on("before_tool", function (ev) {
  if (ev.tool === "run_command" && ev.args && typeof ev.args.command === "string") {
    const cmd = ev.args.command;
    if (cmd.includes("git push") && (cmd.includes("--force") || cmd.includes(" -f"))) {
      return { block: true, reason: "git_guard: force push is disabled by team policy" };
    }
    if (cmd.includes("git reset --hard")) {
      return { block: true, reason: "git_guard: use `goru sessions rewind` instead of git reset --hard" };
    }
  }
  return { block: false };
});

// 3. Register a custom slash command usable in TUI as `/guard`
goru.registerCommand({
  name: "guard",
  description: "Show active git_guard policy rules",
  handler: function (arg) {
    return "git_guard active: blocking `git push --force` and `git reset --hard`" + (arg ? " (arg=" + arg + ")" : "");
  }
});
