"""Build a local review sheet from isolated MyGo test frames. No live UI or provider."""
from base64 import b64encode
from datetime import date
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]
QA = ROOT / "build" / "qa"
TESTS = (
    "ADEVisualAudit.*|ADESidebarSingleProjectAndScopedActions|ADEEmptyTreeHasWorkingNewConversation|"
    "QuickMenu.*|WorkspaceBrowserScreenshots|TerminalConnectionLocationAndAccess|"
    "TerminalWorkspaceConnectionAndInput|TerminalWorkspaceStyledGrid|SettingsSearchClickMarksOnlyLocatedRow|"
    "NativeGeneralInteraction|NativeGeneralThemePreviewUsesOSAppearanceBeforeCommit"
)
# Keep every new frame visible, even when it does not yet have a display name.
GROUPS = {
    "项目与会话": "ade-collapsed 项目列表;ade-expanded 项目与工作树;ade-empty 空工作树;welcome 新任务;sidebar-collapsed 收起侧栏;zero-connections-welcome 首次连接;search-cmdk 搜索任务",
    "菜单与输入": "launcher 新建与连接;model-picker-hover 选择模型;model-picker 选择模型;model-advanced-dialog 模型参数;at-file-picker 引用文件;at-picker 引用文件;slash-command-picker 命令;slash-picker 命令;permission-menu 权限;fixed-permission 引擎权限;attachments 添加附件;add-menu 添加上下文;approval 审批;approval-long-collapsed 审批摘要;approval-long-expanded 审批详情",
    "本机与远程": "local 本机终端;ssh-empty SSH 地址;ssh SSH 连接;connect 连接已有终端;connected-local 本机列表;local-readonly 本机只读;ssh-disconnected SSH 已断开;ssh-readonly SSH 只读;ssh-pending SSH 请求输入;ssh-write SSH 可输入;grid 终端画面;readonly 只读;input 输入",
    "文件与网页": "start 网址输入;article 网页正文;narrow 窄栏阅读;loading 正在读取;timeout 读取超时;placeholder 无法预览;files-code 项目文件;git Git 改动",
    "通用设置": "general 通用;general-menu 主题下拉;general-compact 紧凑窗口;general-compact-menu 紧凑下拉;general-compact-search 搜索设置;general-located 定位终端主题;general-theme-draft 主题预览;general-saved 保存后;settings-general 通用",
    "模型与连接": "settings-models-manager 模型与连接;models-manager 模型与连接;settings-add-source-modal 添加来源;settings-openrouter-form OpenRouter;openrouter-form OpenRouter;settings-local-ai-tools 本机工具;local-tools 本机工具;settings-model-dialog 模型配置;conn-edit-multikey 多密钥;deepseek-form DeepSeek;local-ai-mixed 多种本机工具;ollama-form Ollama",
    "工具与管理": "settings-plugins 插件与工具;settings-rules 规则与技能;settings-security 权限与安全;security 权限与安全;settings-data 数据与存储;settings-gateway Gateway;settings-developer 开发者;automations 自动化;gateway-running Gateway 运行中;rules-populated 规则;sub-aep AEP;sub-aep-editor 编辑 AEP;sub-browser 浏览器设置;sub-hooks Hooks;sub-hooks-editor 编辑 Hook;sub-mcp MCP;sub-mcp-editor 编辑 MCP;sub-media 媒体;sub-skill-editor 编辑技能;sub-tools 工具;sub-ui-plugins 界面插件",
}
LABELS = {key: (group, title) for group, entries in GROUPS.items()
          for key, title in (item.split(" ", 1) for item in entries.split(";"))}


def frame(path):
    name = re.sub(r"^(?:r?\d+-)", "", path.stem)
    state = [label for tag, label in [("dark", "深色"), ("light", "浅色"), ("narrow", "窄窗"), ("wide", "宽窗")]
             if tag in name.split("-")]
    key = "-".join(x for x in name.split("-") if x not in {"dark", "light", "narrow", "wide", "760x600"})
    group, title = LABELS.get(key or name.split("-")[0], ("其他", path.stem))
    if path.stem in {"narrow-light", "narrow-dark"}:
        group, title = LABELS["narrow"]
    return dict(id=path.stem, group=group, title=title, state=" · ".join(state),
                src="data:image/png;base64," + b64encode(path.read_bytes()).decode())


def main():
    QA.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory(dir=QA) as temp:
        env = dict(os.environ, ALVA_ADE_AUDIT_DIR=temp, ALVA_CHAT_SCREENSHOT_DIR=temp,
                   ALVA_HERDR_AUDIT_DIR=temp)
        subprocess.run(["go", "test", "-mod=readonly", "-tags", "desktop", "-count=1",
                        "-run", f"^Test({TESTS})$", "./apps/hub/desktop"], cwd=ROOT, env=env, check=True)
        frames = [frame(path) for path in sorted(Path(temp).glob("*.png"))]
        if not frames:
            raise SystemExit("未生成原生截图")
        groups = list(GROUPS) + ["其他"]
        order = {title: i for i, (_, title) in enumerate(LABELS.values())}
        frames.sort(key=lambda x: (groups.index(x["group"]), order.get(x["title"], len(order)), x["id"]))
        data = json.dumps(frames, ensure_ascii=False).replace("<", r"\u003c")
        template = Path(__file__).with_suffix(".html").read_text()
        page = template.replace("__DATE__", date.today().isoformat()).replace("__FRAMES__", data)
        out = QA / "desktop-review.html"
        staged = Path(temp) / out.name
        staged.write_text(page)
        staged.replace(out)
        print(f"{len(frames)} 张原生测试截图 · {out}")


if __name__ == "__main__":
    main()
