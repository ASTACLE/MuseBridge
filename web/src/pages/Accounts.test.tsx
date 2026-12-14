import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "@/components/confirm-dialog";
import Accounts from "./Accounts";

const account = {
  id: "tok_test", name: "测试账号",
  scopes: { search: true, read: true, write: false, exec: false },
  roots: ["D:\\Workspace\\Muse\\proj"], state: "offline",
  running_tasks: 0, network_enabled: false,
};

let posts: { url: string; method: string; body: unknown }[] = [];
let pending: unknown[] = [];
let accountsList: unknown[] = [account];
let nodesList: unknown[] = [];
let jobsList: Record<string, unknown>[] = [];
let auditEntries: unknown[] = [];
let auditFails = false;
let meshPostFails = false;
let linkSecretSet: boolean | undefined;
let jobError = "";

beforeEach(() => {
  posts = [];
  pending = [];
  accountsList = [account];
  nodesList = [];
  jobsList = [];
  auditEntries = [];
  auditFails = false;
  meshPostFails = false;
  linkSecretSet = undefined;
  jobError = "";
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      const body = init.body ? JSON.parse(String(init.body)) : undefined;
      posts.push({ url, method: init.method, body });
      if (url === "/local/v1/mesh/jobs") {
        const job = {
          id: `job_${jobsList.length + 1}`, kind: body.kind,
          to_id: body.to, status: jobError ? "failed" : "done", path: body.path,
          error: jobError || undefined,
          result: body.kind === "folder_read"
            ? JSON.stringify({ content: "文件里的内容" })
            : JSON.stringify({ entries: [
                { name: "子目录", dir: true },
                { name: "说明.txt", dir: false, size: 2048 },
              ] }),
        };
        jobsList = [...jobsList, job];
        return { ok: true, json: async () => ({ job }) };
      }
      if (meshPostFails && /^\/local\/v1\/accounts\/.+\/mesh$/.test(url)) {
        return { ok: false, statusText: "Bad Request",
          text: async () => JSON.stringify({ error: "白名单保存被后端拒绝" }) };
      }
      const decide = url.match(/^\/local\/v1\/mesh\/jobs\/(.+)\/(approve|reject)$/);
      if (decide) {
        jobsList = jobsList.map((j) => j.id === decide[1]
          ? { ...j, status: decide[2] === "approve" ? "pending" : "rejected" } : j);
      }
      return { ok: true, json: async () => ({ ok: true }) };
    }
    if (url === "/local/v1/workspaces") {
      return { ok: true, json: async () => ({ folders: ["proj"], recent: [] }) };
    }
    if (url === "/local/v1/nodes") {
      return { ok: true, json: async () => ({ nodes: nodesList }) };
    }
    if (url === "/local/v1/mesh/jobs") {
      return { ok: true, json: async () => ({ jobs: jobsList }) };
    }
    if (url.startsWith("/local/v1/mesh/audit")) {
      if (auditFails) {
        return { ok: false, statusText: "Server Error",
          text: async () => JSON.stringify({ error: "审计接口炸了" }) };
      }
      return { ok: true, json: async () => ({ entries: auditEntries }) };
    }
    return {
      ok: true,
      json: async () => ({ accounts: accountsList, pending, workspace: "D:\\Workspace\\Muse", link_secret_set: linkSecretSet }),
    };
  }));
});

function setup() {
  render(
    <ConfirmProvider>
      <Accounts />
    </ConfirmProvider>,
  );
}

describe("Accounts permission editing", () => {
  it("shows permission summary and saves edited scopes", async () => {
    setup();
    expect(await screen.findByText(/能搜索能读，不能写、不能执行/)).toBeInTheDocument();
    await userEvent.click(screen.getByText("测试账号"));
    await userEvent.click(await screen.findByRole("checkbox", { name: "执行" }));
    await userEvent.click(screen.getByRole("button", { name: "保存，立刻生效" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].url).toBe("/local/v1/accounts/tok_test/update");
    expect(posts[0].body).toMatchObject({ search: true, read: true, write: false, exec: true });
  });

  it("approve requires explicitly picking a workspace, not defaulting to all projects", async () => {
    pending = [{
      id: "pair_test", name: "新账号", stage: "waiting_approval",
      scopes: { search: true, read: true, write: false, exec: false },
      roots: [], reported_name: "新账号",
      expires_at: new Date(Date.now() + 600_000).toISOString(),
    }];
    setup();
    await userEvent.click(await screen.findByRole("button", { name: "查看并批准" }));
    const confirmBtn = await screen.findByRole("button", { name: "确认允许接入" });
    expect(confirmBtn).toBeDisabled();
    expect(screen.getAllByText(/还没选工作区/).length).toBeGreaterThan(0);
    await userEvent.click(screen.getByRole("button", { name: "全部项目" }));
    expect(confirmBtn).toBeEnabled();
    await userEvent.click(confirmBtn);
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].url).toBe("/local/v1/pairing/pair_test/approve");
    expect(posts[0].body).toMatchObject({ roots: [] });
  });

  it("pending row shows node fingerprint and unset link secret hint", async () => {
    linkSecretSet = false;
    pending = [{
      id: "pair_test", name: "新账号", stage: "waiting_approval",
      scopes: { search: true, read: true, write: false, exec: false },
      roots: [], reported_name: "新账号", node_fingerprint: "0123456789abcdef",
      expires_at: new Date(Date.now() + 600_000).toISOString(),
    }];
    setup();
    expect(await screen.findByText(/节点指纹/)).toBeInTheDocument();
    expect(screen.getByText("0123456789abcdef")).toBeInTheDocument();
    expect(screen.getByText(/还没填 Link 组网密码/)).toBeInTheDocument();
  });

  it("disable and remove entries call their endpoints", async () => {
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.click(await screen.findByRole("button", { name: "停用这个账号" }));
    await waitFor(() => expect(posts.map((p) => p.url)).toContain("/local/v1/accounts/tok_test/disable"));
    await userEvent.click(screen.getByRole("button", { name: "移除这个账号" }));
    await userEvent.click(await screen.findByRole("button", { name: "移除" }));
    // Method matters: backend remove route must accept this POST
    // (it once only accepted DELETE and every UI removal got 405).
    await waitFor(() => expect(posts).toContainEqual(
      expect.objectContaining({ url: "/local/v1/accounts/tok_test/remove", method: "POST" })));
  });
});

describe("Accounts unsaved edit guard", () => {
  it("collapsing with unsaved changes asks before discarding", async () => {
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.click(await screen.findByRole("checkbox", { name: "执行" }));
    await userEvent.click(screen.getByRole("button", { name: /测试账号，离线，收起设置/ }));
    expect(await screen.findByText(/放弃对「测试账号」的未保存修改/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "放弃修改" }));
    expect(screen.queryByRole("button", { name: "保存，立刻生效" })).not.toBeInTheDocument();
  });
});

describe("Accounts four states", () => {
  it("load failure shows error with retry, not skeleton or empty", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("网关没响应"); }));
    setup();
    expect(await screen.findByText(/账号列表加载失败/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
    expect(screen.queryByText(/还没有 Muse 连着这台电脑/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "添加账号" })).not.toBeInTheDocument();
  });
});

describe("Accounts sections, summary, sorting (design step 1)", () => {
  const mk = (id: string, name: string, state: string, minAgo: number, extra = {}) => ({
    id, name, state, running_tasks: 0, network_enabled: false,
    scopes: { search: true, read: true, write: false, exec: false },
    roots: ["D:\\Workspace\\Muse\\proj"],
    last_activity: new Date(Date.now() - minAgo * 60000).toISOString(),
    ...extra,
  });

  it("shows counted sections, real summary, online-first sort", async () => {
    accountsList = [
      mk("a1", "停用甲", "disabled", 1),
      mk("a2", "离线旧", "offline", 600),
      mk("a3", "在线甲", "online", 300),
      mk("a4", "离线新", "offline", 5),
    ];
    pending = [{
      id: "pair_w", name: "等待者", stage: "waiting_join",
      scopes: { search: true, read: true, write: false, exec: false },
      roots: [], expires_at: new Date(Date.now() + 600_000).toISOString(),
    }];
    setup();
    expect(await screen.findByText("4 个账号 · 1 在线 · 2 离线 · 1 已停用")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "待处理（1）" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "已接入账号（4）" })).toBeInTheDocument();
    const rows = screen.getAllByRole("button", { name: /展开设置/ })
      .map((b) => b.getAttribute("aria-label"));
    expect(rows).toEqual([
      "在线甲，在线，展开设置",
      "离线新，离线，展开设置",
      "离线旧，离线，展开设置",
      "停用甲，已停用，展开设置",
    ]);
  });

  it("hides the pending section when there is nothing pending", async () => {
    setup();
    expect(await screen.findByRole("heading", { name: "已接入账号（1）" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /待处理/ })).not.toBeInTheDocument();
    expect(screen.getByText("1 个账号 · 0 在线 · 1 离线 · 0 已停用")).toBeInTheDocument();
  });

  it("shows current task and device collapsed, only with real data", async () => {
    accountsList = [mk("a1", "干活甲", "online", 1,
      { current_task: "账号页分区改造", device: "示例设备", running_tasks: 1 })];
    setup();
    expect(await screen.findByText("正在做：账号页分区改造")).toBeInTheDocument();
    expect(screen.getByText("设备 示例设备")).toBeInTheDocument();
  });

  it("no current-task line when backend gives none", async () => {
    setup();
    await screen.findByText("测试账号");
    expect(screen.queryByText(/正在做：/)).not.toBeInTheDocument();
  });

  it("network switch uses MuseMesh wording, field unchanged", async () => {
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    const box = await screen.findByRole("checkbox", { name: /允许 MuseMesh 节点工具自动组网进 Link/ });
    expect(screen.getByText(/开着时节点工具自动组网进 Link/)).toBeInTheDocument();
    expect(screen.getByText(/关着时它自己装 EasyTier 进 Link/)).toBeInTheDocument();
    expect(screen.queryByText(/大阪网关/)).not.toBeInTheDocument();
    await userEvent.click(box);
    await userEvent.click(screen.getByRole("button", { name: "保存，立刻生效" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].body).toMatchObject({ network_enabled: true });
  });
});

describe("Accounts MuseMesh node control (step 4)", () => {
  const onlineAccount = {
    ...account, state: "online",
    mesh: { file_transfer: false, remote_folder: true, folder_write: false,
      folder_delete: false, cross_exec: false, exec_whitelist: [] },
  };
  const node = {
    token_id: "tok_test", name: "测试账号", online: true,
    virtual_ip: "10.0.0.5", version: "0.1.0", network_up: true,
    last_seen: new Date(Date.now() - 2 * 60000).toISOString(),
  };

  it("shows node fields collapsed only with real node data", async () => {
    accountsList = [onlineAccount];
    nodesList = [node];
    setup();
    expect(await screen.findByText(/节点 10\.0\.0\.5 · 心跳 2 分钟前 · 节点版本 0\.1\.0 · 组网通/))
      .toBeInTheDocument();
  });

  it("no node line when account has no node tool data", async () => {
    nodesList = [{ token_id: "tok_test", name: "测试账号", online: false }];
    setup();
    await screen.findByText("测试账号");
    expect(screen.queryByText(/节点 10\./)).not.toBeInTheDocument();
    expect(screen.queryByText(/组网通|组网不通/)).not.toBeInTheDocument();
    expect(screen.queryByText(/心跳/)).not.toBeInTheDocument();
  });

  it("mesh role tiers save instantly; folder write/delete need file tier first", async () => {
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    // Default tier is report-only; folder switches are disabled.
    expect(await screen.findByRole("button", { name: "只汇报" }))
      .toHaveAttribute("aria-pressed", "true");
    const writeBox = screen.getByRole("checkbox", { name: "文件夹写入" });
    expect(writeBox).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("checkbox", { name: "文件夹删除" })).toHaveAttribute("aria-disabled", "true");
    await userEvent.click(screen.getByRole("button", { name: "可传文件" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].url).toBe("/local/v1/accounts/tok_test/mesh");
    expect(posts[0].body).toMatchObject({
      mesh: { role: "file", file_transfer: true, remote_folder: true,
        folder_write: false, cross_exec: false },
    });
    await waitFor(() => expect(writeBox).not.toHaveAttribute("aria-disabled", "true"));
    await userEvent.click(screen.getByRole("button", { name: "可执行" }));
    await waitFor(() => expect(posts).toHaveLength(2));
    expect(posts[1].body).toMatchObject({
      mesh: { role: "exec", file_transfer: true, remote_folder: true, cross_exec: true },
    });
    expect(screen.getByText(/每次都要你在这里批准，或命令在白名单里才放行/)).toBeInTheDocument();
    // Downgrading to report forces every switch off in one save.
    await userEvent.click(screen.getByRole("button", { name: "只汇报" }));
    await waitFor(() => expect(posts).toHaveLength(3));
    expect(posts[2].body).toMatchObject({
      mesh: { role: "report", file_transfer: false, remote_folder: false,
        folder_write: false, folder_delete: false, cross_exec: false },
    });
  });

  it("legacy mesh switches derive the tier without a role field", async () => {
    accountsList = [{ ...account, mesh: { cross_exec: true, exec_whitelist: [] } }];
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    expect(await screen.findByRole("button", { name: "可执行" }))
      .toHaveAttribute("aria-pressed", "true");
  });

  it("remote folder share_dir error is humanized, not raw English", async () => {
    accountsList = [onlineAccount];
    nodesList = [node];
    jobError = "share_dir not configured on this node";
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.click(await screen.findByRole("button", { name: "列目录" }));
    expect(await screen.findByText(/共享目录还没建好/)).toBeInTheDocument();
    expect(screen.queryByText(/share_dir not configured/)).not.toBeInTheDocument();
  });

  it("pending exec approval is pinned with approve and confirmed reject", async () => {
    jobsList = [{
      id: "job_exec", kind: "exec", status: "pending_approval",
      from_id: "tok_a", from_name: "甲账号",
      to_id: "tok_test", to_name: "测试账号", command: "echo 你好",
    }];
    setup();
    expect(await screen.findByRole("heading", { name: "待批准执行（1）" })).toBeInTheDocument();
    expect(screen.getByText(/「甲账号」想让「测试账号」执行命令/)).toBeInTheDocument();
    expect(screen.getByText("echo 你好")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "批准执行" }));
    await waitFor(() => expect(posts.map((p) => p.url))
      .toContain("/local/v1/mesh/jobs/job_exec/approve"));
    await waitFor(() => expect(screen.queryByRole("heading", { name: /待批准执行/ }))
      .not.toBeInTheDocument());
  });

  it("rejecting pending exec asks for confirmation first", async () => {
    jobsList = [{
      id: "job_exec2", kind: "exec", status: "pending_approval",
      from_name: "甲账号", to_name: "测试账号", command: "rm -rf x",
    }];
    setup();
    await userEvent.click(await screen.findByRole("button", { name: "拒绝" }));
    expect(await screen.findByText("拒绝这次跨账号执行？")).toBeInTheDocument();
    expect(posts).toHaveLength(0);
    await userEvent.click(screen.getByRole("button", { name: "拒绝" }));
    await waitFor(() => expect(posts.map((p) => p.url))
      .toContain("/local/v1/mesh/jobs/job_exec2/reject"));
  });

  it("audit empty state is honest, entries show human op and result", async () => {
    setup();
    expect(await screen.findByText(/还没有矩阵审计记录/)).toBeInTheDocument();
  });

  it("audit entries render; failure shows error with retry, not empty", async () => {
    auditEntries = [{
      time: new Date().toISOString(), token_id: "tok_test",
      op: "mesh_folder", detail: "读了 说明.txt", result: "ok",
    }];
    setup();
    expect(await screen.findByText("远程文件夹")).toBeInTheDocument();
    expect(screen.getByText("读了 说明.txt")).toBeInTheDocument();
    expect(screen.getByText("成功")).toBeInTheDocument();
  });

  it("audit load failure is not disguised as empty", async () => {
    auditFails = true;
    setup();
    expect(await screen.findByText(/矩阵审计加载失败：审计接口炸了/)).toBeInTheDocument();
    expect(screen.queryByText(/还没有矩阵审计记录/)).not.toBeInTheDocument();
  });

  it("remote folder lists entries and reads a file via mesh jobs", async () => {
    accountsList = [onlineAccount];
    nodesList = [node];
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.click(await screen.findByRole("button", { name: "列目录" }));
    expect(await screen.findByText(/子目录（文件夹）/)).toBeInTheDocument();
    expect(screen.getByText(/说明\.txt/)).toBeInTheDocument();
    expect(posts[0].url).toBe("/local/v1/mesh/jobs");
    expect(posts[0].body).toMatchObject({ to: "tok_test", kind: "folder_list" });
    // 写/删开关没开，按钮不出现
    expect(screen.queryByRole("button", { name: /写入文件/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /删除 说明/ })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "查看文件 说明.txt" }));
    expect(await screen.findByText("文件里的内容")).toBeInTheDocument();
    expect(posts[1].body).toMatchObject({ kind: "folder_read", path: "说明.txt" });
  });
});

describe("Accounts exec whitelist editing", () => {
  const withWhitelist = (list: string[], crossExec = true) => ({
    ...account, state: "online",
    mesh: { file_transfer: false, remote_folder: false, folder_write: false,
      folder_delete: false, cross_exec: crossExec, exec_whitelist: list },
  });

  it("empty whitelist is honest; cross-exec off says it does not take effect yet", async () => {
    accountsList = [withWhitelist([], false)];
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    expect(await screen.findByText(/还没有白名单条目/)).toBeInTheDocument();
    expect(screen.getByText(/现在没选「可执行」档，白名单填了也不生效/)).toBeInTheDocument();
    expect(screen.getByText(/逐词完全一致/)).toBeInTheDocument();
  });

  it("lists entries as command plus args and adds a new one with instant save", async () => {
    accountsList = [withWhitelist(["git status"])];
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    expect(await screen.findByText("git")).toBeInTheDocument();
    expect(screen.getByText("status")).toBeInTheDocument();
    await userEvent.type(screen.getByLabelText("白名单命令"), "npm");
    await userEvent.type(screen.getByLabelText("白名单参数"), "run  build");
    await userEvent.click(screen.getByRole("button", { name: "添加到白名单" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].url).toBe("/local/v1/accounts/tok_test/mesh");
    expect(posts[0].body).toMatchObject({
      mesh: { cross_exec: true, exec_whitelist: ["git status", "npm run build"] },
    });
    // 保存成功后输入清空、新条目上屏
    await waitFor(() => expect(screen.getByLabelText("白名单命令")).toHaveValue(""));
    expect(await screen.findByText("npm")).toBeInTheDocument();
  });

  it("rejects shell metacharacters and duplicates locally without saving", async () => {
    accountsList = [withWhitelist(["git status"])];
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.type(await screen.findByLabelText("白名单命令"), "echo");
    await userEvent.type(screen.getByLabelText("白名单参数"), "hi; rm -rf x");
    await userEvent.click(screen.getByRole("button", { name: "添加到白名单" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/不支持管道、重定向、串联命令/);
    expect(posts).toHaveLength(0);
    // cmd.exe 特殊符号同样本地拦截（与后端元字符表一致）
    await userEvent.clear(screen.getByLabelText("白名单参数"));
    await userEvent.type(screen.getByLabelText("白名单参数"), "%PATH%");
    await userEvent.click(screen.getByRole("button", { name: "添加到白名单" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/shell 符号/);
    expect(posts).toHaveLength(0);
    // 参数旗标风险明示（find -exec 一类）
    expect(screen.getByText(/find 的 -exec/)).toBeInTheDocument();
    await userEvent.clear(screen.getByLabelText("白名单命令"));
    await userEvent.clear(screen.getByLabelText("白名单参数"));
    await userEvent.type(screen.getByLabelText("白名单命令"), "git");
    await userEvent.type(screen.getByLabelText("白名单参数"), "status");
    await userEvent.click(screen.getByRole("button", { name: "添加到白名单" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/已经在白名单里了/);
    expect(posts).toHaveLength(0);
  });

  it("deleting an entry asks for confirmation, then saves the shorter list", async () => {
    accountsList = [withWhitelist(["git status", "echo"])];
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.click(await screen.findByRole("button", { name: "删除白名单条目 git status" }));
    expect(await screen.findByText("从白名单删掉「git status」？")).toBeInTheDocument();
    expect(posts).toHaveLength(0);
    await userEvent.click(screen.getByRole("button", { name: "删掉" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].body).toMatchObject({ mesh: { exec_whitelist: ["echo"] } });
    await waitFor(() => expect(
      screen.queryByRole("button", { name: "删除白名单条目 git status" }),
    ).not.toBeInTheDocument());
  });

  it("save failure rolls the list back and keeps the typed input", async () => {
    accountsList = [withWhitelist(["git status"])];
    meshPostFails = true;
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.type(await screen.findByLabelText("白名单命令"), "npm");
    await userEvent.click(screen.getByRole("button", { name: "添加到白名单" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    // 回滚：npm 没进列表，输入还留着可重试
    await waitFor(() => expect(
      screen.queryByRole("button", { name: "删除白名单条目 npm" }),
    ).not.toBeInTheDocument());
    expect(screen.getByLabelText("白名单命令")).toHaveValue("npm");
    expect(screen.getByRole("button", { name: "删除白名单条目 git status" }))
      .toBeInTheDocument();
  });
});
