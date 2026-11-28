// @vitest-environment jsdom

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BotDetailPage } from "./bot-detail";

const appFixtures = vi.hoisted(() => ({
  installations: [] as any[],
  builtins: [] as any[],
  listed: [] as any[],
  marketplace: [] as any[],
}));

const navigateMock = vi.fn();
const confirmMock = vi.fn();
const deleteBotMock = vi.fn();
const toastMock = vi.fn();

vi.mock("react-router-dom", () => ({
  Link: ({ children, to, ...props }: any) => (
    <a href={typeof to === "string" ? to : "#"} {...props}>
      {children}
    </a>
  ),
  useNavigate: () => navigateMock,
  useParams: () => ({ id: "bot-1" }),
}));

vi.mock("../lib/api", () => ({
  botDisplayName: (bot: { display_name?: string; name: string }) => bot.display_name || bot.name,
}));

vi.mock("@/hooks/use-bots", () => ({
  useBot: () => ({
    data: {
      id: "bot-1",
      name: "bot-1",
      display_name: "Existing Bot",
      provider: "ilink",
      status: "connected",
      can_send: true,
      ai_enabled: false,
      ai_model: "",
      reminder_hours: 0,
    },
    isLoading: false,
  }),
  useBotApps: () => ({ data: appFixtures.installations }),
  useDeleteBot: () => ({
    mutate: (
      id: string,
      options?: {
        onSuccess?: () => void;
        onError?: (error: Error) => void;
        onSettled?: () => void;
      },
    ) => {
      Promise.resolve(deleteBotMock(id))
        .then(() => options?.onSuccess?.())
        .catch((error) => options?.onError?.(error))
        .finally(() => options?.onSettled?.());
    },
  }),
  useUpdateBot: () => ({ mutate: vi.fn() }),
  useSetBotAI: () => ({ mutate: vi.fn() }),
  useSetBotAIModel: () => ({ mutate: vi.fn() }),
}));

vi.mock("@/hooks/use-apps", () => ({
  useApps: () => ({ data: appFixtures.listed }),
  useAvailableModels: () => ({ data: [] }),
}));

vi.mock("@/hooks/use-marketplace", () => ({
  useBuiltinApps: () => ({ data: appFixtures.builtins }),
  useMarketplaceApps: () => ({ data: appFixtures.marketplace }),
  useSyncMarketplaceApp: () => ({ mutate: vi.fn() }),
}));

vi.mock("@/hooks/use-toast", () => ({
  useToast: () => ({ toast: toastMock }),
}));

vi.mock("@/components/ui/confirm-dialog", () => ({
  useConfirm: () => ({
    confirm: (...args: any[]) => confirmMock(...args),
    ConfirmDialog: null,
  }),
}));

vi.mock("@/components/ui/tooltip", () => ({
  Tooltip: ({ children }: any) => <>{children}</>,
  TooltipTrigger: ({ children }: any) => <>{children}</>,
  TooltipContent: ({ children }: any) => <>{children}</>,
}));

describe("BotDetailPage", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    appFixtures.installations = [];
    appFixtures.builtins = [];
    appFixtures.listed = [];
    appFixtures.marketplace = [];
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    confirmMock.mockResolvedValue(true);
    deleteBotMock.mockResolvedValue({ ok: true });
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    vi.clearAllMocks();
  });

  async function renderPage() {
    await act(async () => {
      root.render(<BotDetailPage />);
    });
  }

  function getDeleteButton() {
    const deleteButton = container.querySelector(
      'button[aria-label="删除账号"]',
    ) as HTMLButtonElement | null;
    expect(deleteButton).not.toBeNull();
    return deleteButton!;
  }

  async function clickDeleteButton() {
    const deleteButton = getDeleteButton();

    await act(async () => {
      deleteButton?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
  }

  it.each(["builtins", "listed"] as const)("allows another installation of an installed %s app", async (catalog) => {
    appFixtures.installations = [{ id: "inst-existing", app_id: "app-openclaw", app_name: "OpenClaw", app_slug: "openclaw", handle: "work", enabled: true }];
    appFixtures[catalog] = [{ id: "app-openclaw", slug: "openclaw", name: "OpenClaw", description: "Assistant" }];
    await renderPage();
    const button = Array.from(container.querySelectorAll("button")).find((item) => item.textContent?.includes("安装另一个"));
    expect(button).toBeDefined();
    await act(async () => { button!.click(); });
    expect(navigateMock).toHaveBeenCalledWith("/dashboard/accounts/bot-1/install/app-openclaw");
    expect(container.querySelector('a[href="/dashboard/accounts/bot-1/apps/inst-existing"]')).not.toBeNull();
    expect(container.textContent).toContain("@work");
  });

  it("keeps the first-install action available", async () => {
    appFixtures.builtins = [{ id: "app-openclaw", slug: "openclaw", name: "OpenClaw" }];
    await renderPage();
    const button = Array.from(container.querySelectorAll("button")).find((item) => item.textContent?.trim() === "安装");
    expect(button).toBeDefined();
    await act(async () => { button!.click(); });
    expect(navigateMock).toHaveBeenCalledWith("/dashboard/accounts/bot-1/install/app-openclaw");
  });

  it("shows the expiry reminder controls instead of misleading auto-renew wording", async () => {
    await renderPage();

    expect(container.textContent).toContain("到期提醒");
    expect(container.textContent).not.toContain("自动续期");
  });

  it("deletes the current bot after confirmation", async () => {
    await renderPage();
    await clickDeleteButton();

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
      expect(deleteBotMock).toHaveBeenCalledWith("bot-1");
      expect(navigateMock).toHaveBeenCalledWith("/dashboard/accounts");
      expect(toastMock).toHaveBeenCalled();
    });
  });

  it("does not delete when confirmation is cancelled", async () => {
    confirmMock.mockResolvedValue(false);

    await renderPage();
    await clickDeleteButton();

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
    });
    expect(deleteBotMock).not.toHaveBeenCalled();
    expect(navigateMock).not.toHaveBeenCalled();
  });

  it("does not open duplicate confirmation dialogs while confirmation is pending", async () => {
    let resolveConfirm: ((value: boolean) => void) | undefined;
    confirmMock.mockImplementation(
      () =>
        new Promise<boolean>((resolve) => {
          resolveConfirm = resolve;
        }),
    );

    await renderPage();
    const deleteButton = getDeleteButton();

    await act(async () => {
      deleteButton.click();
      deleteButton.click();
    });

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
      expect(deleteButton.disabled).toBe(true);
    });

    resolveConfirm?.(false);

    await vi.waitFor(() => {
      expect(deleteButton.disabled).toBe(false);
    });
    expect(deleteBotMock).not.toHaveBeenCalled();
  });

  it("shows an error toast when deletion fails", async () => {
    deleteBotMock.mockRejectedValue(new Error("delete failed"));

    await renderPage();
    await clickDeleteButton();

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
      expect(deleteBotMock).toHaveBeenCalledWith("bot-1");
      expect(toastMock).toHaveBeenCalledWith(
        expect.objectContaining({
          variant: "destructive",
          title: "删除失败",
          description: "delete failed",
        }),
      );
    });
    expect(navigateMock).not.toHaveBeenCalled();
  });

  it("does not trigger duplicate deletes while a delete is already in flight", async () => {
    let resolveDelete: ((value: { ok: true }) => void) | undefined;
    deleteBotMock.mockImplementation(
      () =>
        new Promise<{ ok: true }>((resolve) => {
          resolveDelete = resolve;
        }),
    );

    await renderPage();
    const deleteButton = getDeleteButton();

    await act(async () => {
      deleteButton.click();
      deleteButton.click();
    });

    await vi.waitFor(() => {
      expect(deleteBotMock).toHaveBeenCalledTimes(1);
      expect(deleteButton.disabled).toBe(true);
    });

    resolveDelete?.({ ok: true });

    await vi.waitFor(() => {
      expect(navigateMock).toHaveBeenCalledWith("/dashboard/accounts");
      expect(toastMock).toHaveBeenCalledTimes(1);
    });
  });
});
