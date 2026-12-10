// dxc-guard: enforces DXC_PHASE tool boundaries when running pi standalone or via dxc.
type ToolCallEvent = {
  toolName: string;
  input?: Record<string, unknown>;
};

type ExtensionAPI = {
  on(
    event: "tool_call",
    handler: (ev: ToolCallEvent) => Promise<{ block?: boolean; reason?: string } | void>,
  ): void;
};

const SPEC_ALLOWED_PREFIXES = ["docs/plans/", "docs/adr/"];
const FORBIDDEN_IMPLEMENT_CMDS = [
  /\bgit\s+(commit|push|merge|rebase)\b/,
  /\b(go\s+test|pytest|npm\s+test|npm\s+run\s+test|pnpm\s+test|pnpm\s+run\s+test|yarn\s+test|yarn\s+run\s+test|bun\s+test|vitest|jest|cargo\s+test|dotnet\s+test|task\s+test|task\s+unit-tests)\b/,
];

function normalizePath(pathArg: string): string {
  const cwd = process.cwd().replace(/\/+$/, "");
  let normalized = pathArg;
  if (cwd && normalized.startsWith(`${cwd}/`)) {
    normalized = normalized.slice(cwd.length + 1);
  }
  return normalized.replace(/^\.\//, "");
}

export default function dxcGuard(pi: ExtensionAPI) {
  const phase = (process.env.DXC_PHASE || "").toLowerCase();
  if (!phase) return;

  pi.on("tool_call", async (ev) => {
    const tool = ev.toolName.toLowerCase();
    const pathArg = String(ev.input?.path || "");
    const cmdArg = String(ev.input?.command || "");

    if (phase === "metadata") {
      return { block: true, reason: "dxc-metadata is tool-free" };
    }

    if (phase === "finalize") {
      if (tool === "edit" || tool === "write" || tool === "bash") {
        return { block: true, reason: "dxc-finalize is read-only" };
      }
      return;
    }

    if (phase === "review") {
      if (tool === "edit" || tool === "write") {
        const normalized = normalizePath(pathArg);
        const hasTraversal = normalized.split("/").includes("..");
        const allowed = !hasTraversal && normalized.startsWith("docs/reviews/");
        if (!allowed) {
          return {
            block: true,
            reason: `dxc-review may only edit docs/reviews/** (got ${pathArg})`,
          };
        }
      }
    }

    if (phase === "coverage") {
      if (tool === "edit" || tool === "write") {
        return { block: true, reason: `dxc-${phase} is read-only` };
      }
    }

    if (phase === "spec") {
      if (tool === "edit" || tool === "write") {
        const normalized = normalizePath(pathArg);
        const hasTraversal = normalized.split("/").includes("..");
        const allowed =
          !hasTraversal && SPEC_ALLOWED_PREFIXES.some((p) => normalized.startsWith(p));
        if (!allowed) {
          return {
            block: true,
            reason: `dxc-spec may only edit docs/plans/** and docs/adr/** (got ${pathArg})`,
          };
        }
      }
      if (tool === "bash" && /\bgit\s+(commit|push|merge)\b/.test(cmdArg)) {
        return { block: true, reason: "dxc-spec cannot commit or push" };
      }
    }

    if (phase === "implement" && tool === "bash") {
      for (const pattern of FORBIDDEN_IMPLEMENT_CMDS) {
        if (pattern.test(cmdArg)) {
          return {
            block: true,
            reason: `dxc-implement cannot run ${cmdArg}`,
          };
        }
      }
    }
  });
}
