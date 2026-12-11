// Example Goru TypeScript Plugin (native TS type stripping via MoeJS — no tsc needed!)
// Copy to ~/.config/goru/plugins/ or <workspace>/.goru/plugins/ (then run `goru trust`).

interface BumpArgs {
  version: string;
  part?: "major" | "minor" | "patch";
}

function bumpSemver(version: string, part: "major" | "minor" | "patch"): string {
  const clean = version.replace(/^v/, "");
  const parts = clean.split(".").map((n: string) => parseInt(n, 10) || 0);
  while (parts.length < 3) parts.push(0);
  if (part === "major") {
    parts[0] += 1;
    parts[1] = 0;
    parts[2] = 0;
  } else if (part === "minor") {
    parts[1] += 1;
    parts[2] = 0;
  } else {
    parts[2] += 1;
  }
  return "v" + parts.slice(0, 3).join(".");
}

goru.registerTool({
  name: "semver_bump",
  description: "Compute the next semantic version (major|minor|patch) from a version string.",
  riskLevel: "read",
  parameters: {
    type: "object",
    properties: {
      version: { type: "string", description: "Current version, e.g. v2.0.0" },
      part: { type: "string", enum: ["major", "minor", "patch"] }
    },
    required: ["version"]
  },
  execute: function (args: BumpArgs) {
    const part = args.part || "patch";
    return {
      previous: args.version,
      next: bumpSemver(args.version, part),
      part: part
    };
  }
});

goru.registerCommand({
  name: "release-check",
  description: "Show release readiness checklist",
  handler: function (ver: string) {
    const label = ver || "next release";
    return `Release checklist for ${label}: 1) go test -race ./... 2) go vet ./... 3) update CHANGELOG 4) tag`;
  }
});
