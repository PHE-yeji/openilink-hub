// @vitest-environment jsdom

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { InstallationDetailPage } from "./installation-detail";

const fixture = vi.hoisted(() => ({
  app: { id: "app", name: "Tools", slug: "tools", tools: [{ name: "shared", description: "Shared function" }] },
  inst: { id: "inst", app_id: "app", bot_id: "bot", enabled: true, tools_override: false, tools: [] as any[] },
}));

vi.mock("@/hooks/use-bots", () => ({
  useBotApps: () => ({ data: [fixture.inst], isLoading: false }),
  useBots: () => ({ data: [] }),
}));

vi.mock("@/hooks/use-apps", () => ({
  useApp: () => ({ data: fixture.app }),
  invalidateAllAppQueries: vi.fn(),
}));

describe("InstallationDetailPage effective tools", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
  });

  it.each([
    { name: "inherits shared tools", override: false, tools: [], expected: "Shared function", absent: "Private function" },
    { name: "replaces shared tools", override: true, tools: [{ name: "private", description: "Private function" }], expected: "Private function", absent: "Shared function" },
    { name: "shows explicit empty override", override: true, tools: [], expected: "暂无可用工具", absent: "Shared function" },
  ])("$name", async ({ override, tools, expected, absent }) => {
    fixture.inst.tools_override = override;
    fixture.inst.tools = tools;
    await act(async () => {
      root.render(
        <QueryClientProvider client={new QueryClient()}>
          <MemoryRouter initialEntries={["/dashboard/accounts/bot/apps/inst"]}>
            <Routes>
              <Route path="/dashboard/accounts/:id/apps/:iid" element={<InstallationDetailPage />} />
            </Routes>
          </MemoryRouter>
        </QueryClientProvider>,
      );
    });
    const toolsTab = Array.from(container.querySelectorAll("button")).find((button) => button.textContent === "命令 / 工具");
    expect(toolsTab).toBeDefined();
    await act(async () => {
      toolsTab!.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    expect(container.textContent).toContain(expected);
    expect(container.textContent).not.toContain(absent);
  });
});
