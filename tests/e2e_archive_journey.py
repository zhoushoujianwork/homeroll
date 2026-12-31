"""Full UI journey, including release and restore. Only synthetic files in
private temporary directories are used. Pass JOURNEY_PEER_PARENT on a volume
different from the system temporary directory. No operation targets a live Core.
"""
from functools import partial
from hashlib import sha256
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.parse import urlsplit
from urllib.request import urlopen
from urllib.error import HTTPError
import os

from playwright.sync_api import expect, sync_playwright
from e2e_archive_destinations import checked_api, isolated_core, make_scene_png
from e2e_coverage_ui import open_fixture


def digest(path):
    h = sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def journey(browser, base, root, peer, width, height, out):
    source, old, home = (root / name for name in ("相机导入", "往年备份", "家庭归档"))
    for folder in (source, old, home):
        folder.mkdir()
    for i, name in enumerate(["湖畔", "远山", "日落"]):
        photo = source / (name + ".png")
        make_scene_png(photo, 325 + i, i * 28)
        if i != 2:
            (old / (name + " · 原图.png")).write_bytes(photo.read_bytes())
    for folder in (source, old):
        with (folder / "海边.mp4").open("wb") as f:
            f.truncate(256_000_000)
    originals = {p: digest(p) for p in source.iterdir()}
    history = {p: digest(p) for p in old.iterdir()}
    hashes = set(originals.values())
    api = partial(checked_api, base)
    for folder, name in [(source, source.name), (peer, "移动硬盘")]:
        api("scan/local", dict(kind="local", path=str(folder), source_name=name))
    api("archive/config", dict(target_kind="local", target_location=str(home), volume_name=home.name,
                               screenshot_mode="original", burst_mode="all"))
    routes = ["summary", "archive/existing", "archive/existing/task", "archive/existing/preview",
              "archive/existing/apply", "archive/tiers/preview", "archive/tiers/apply",
              "archive/tiers/run/preview", "archive/tiers/run/apply", "cleanup/logs",
              "cleanup/batches", "cleanup/batches/preview", "cleanup/batches/restore"]
    page, writes, errors = open_fixture(browser, base, width, height, "zh-CN", "light",
                                        ["/api/" + key for key in routes])
    page.set_default_timeout(15000)

    def thumbnail(route):
        query = urlsplit(route.request.url).query
        try:
            with urlopen(base + "/api/archive/results/thumb?" + query, timeout=10) as res:
                route.fulfill(body=res.read(), content_type=res.headers["Content-Type"],
                              headers={"Access-Control-Allow-Origin": "*"})
        except HTTPError as exc:
            # The large-file fixture is sparse and has no video poster.
            route.fulfill(status=exc.code, body="")
    page.route("**/api/archive/results/thumb?*", thumbnail)

    def shot(name, el, align="center"):
        el.wait_for(state="visible")
        el.evaluate("(el,block) => el.scrollIntoView({block,behavior:'instant'})", align)
        page.mouse.move(1, 1)
        page.wait_for_timeout(260)
        assert el.evaluate("e => e.scrollWidth <= e.clientWidth + 1 && e.getBoundingClientRect().right <= innerWidth")
        page.screenshot(path=str(out / f"{width}-{name}.png"), animations="disabled")
        print(width, name, flush=True)

    def button(el, label):
        return el.get_by_role("button", name=label, exact=True)

    def verify_peers():
        for folder in (home, peer):
            copies = [p for p in folder.rglob("*") if p.is_file() and p.suffix in (".png", ".mp4")]
            assert len(copies) == len(originals) and {digest(p) for p in copies} == hashes

    try:
        page.locator(".nav-item").filter(has_text="归档同步").first.click()
        coverage = page.locator(".archive-coverage")
        picker = coverage.locator("select")
        picker.select_option(label=source.name)
        sid = picker.input_value()
        title = page.locator("[data-existing-open]")
        expect(title).to_be_enabled()
        page.locator('[data-archive-pane="regular"]').click()
        expect(page.locator(".archive-editor")).to_be_visible()
        expect(coverage).to_be_hidden()
        page.locator('[data-archive-pane="overview"]').click()
        expect(page.locator(".archive-editor")).to_be_hidden()
        expect(picker).to_have_value(sid)
        shot("01-source", coverage)
        dialog = page.locator("dialog.existing-backup[open]")
        for large in (False, True):
            if not large:
                title.click()
                dialog.locator("[data-existing-root]").fill(str(old))
                shot("02-folder", dialog)
                dialog.locator("[data-existing-preview]").click()
            else:
                dialog.locator("[data-existing-next]").click()
                dialog.locator("[data-existing-pause]").click()
                expect(dialog.locator("[data-existing-resume]")).to_be_enabled()
                shot("05-pause", dialog)
                page.keyboard.press("Escape")
                expect(title).to_have_text("核验已暂停")
                title.click()
                dialog.locator("[data-existing-resume]").click()
            confirm = dialog.locator("[data-existing-apply]")
            expect(confirm).to_be_enabled(timeout=15000)
            shot("06-large" if large else "03-matches", dialog)
            confirm.click()
            expect(dialog.locator("[data-existing-result]")).to_be_visible(timeout=15000)
            count = 3 if large else 2
            assert len(api("archive/existing?source_id=" + sid)["items"]) == count
            shot("07-registered" if large else "04-registered", dialog)
            if large:
                dialog.locator("[data-existing-repair]").click()
        repair = page.locator("dialog.archive-repair[open]")
        confirm = button(repair, "确认补备份 1 项")
        expect(confirm).to_be_enabled()
        expect(repair).to_contain_text("未登记项")
        expect(repair.locator("summary")).to_have_text("日落.png")
        shot("08-repair", repair)
        page.keyboard.press("Escape")
        expect(title).to_be_focused()
        assert not list(home.iterdir()) and not list(peer.iterdir())
        tiers = page.locator(".archive-tiers[data-ready=true]")
        title.click()
        dialog.locator("[data-existing-history] > summary").click()
        dialog.locator("[data-existing-repair]").click()
        expect(confirm).to_be_enabled()
        assert not list(home.iterdir())
        confirm.click()
        expect(repair).to_have_count(0)
        expect(coverage.locator(".coverage-records summary")).to_contain_text("本地归档 · 1", timeout=15000)
        expect(picker).to_have_value(sid)
        expect(page.locator(".archive-results[data-ready=true] .results-stats")).to_contain_text("1 份副本")
        assert [digest(p) for p in home.rglob("*.png")] == [originals[source / "日落.png"]]
        assert not list(peer.iterdir())
        assert all(digest(p) == h for p, h in {**history, **originals}.items())
        assert [body["repair_group"] for path, body in writes if path == "/api/archive/preview"] == ["unregistered"] * 2
        assert [body.get("confirm") for path, body in writes if path == "/api/jobs/archive"] == [True]
        shot("09-repaired", coverage)
        page.locator('[data-archive-pane="tiers"]').click()
        bottom = tiers.locator('[data-bottom="true"]')
        card = tiers.locator(".tier-card").filter(has_text="移动硬盘")
        shot("10-layout", tiers)
        card.locator("strong").drag_to(bottom.locator("b").first)
        expect(bottom.locator(".tier-card")).to_have_count(2)
        tiers.locator(".tier-retain").select_option("after")
        shot("11-peers", tiers)
        button(tiers, "预览分层设置").click()
        expect(button(tiers, "确认保存布局")).to_be_enabled()
        shot("12-save", tiers)
        button(tiers, "确认保存布局").click()
        expect(button(tiers, "预览分层归档")).to_be_enabled()
        button(tiers, "预览分层归档").click()
        expect(button(tiers, "确认复制")).to_be_enabled()
        shot("13-copy", tiers)
        button(tiers, "确认复制").click()
        expect(tiers.locator('[role="status"]')).to_contain_text("已完成分层归档 4 项", timeout=30000)
        verify_peers()
        expect(bottom.locator(".tier-caption").filter(has_text="4 份副本")).to_have_count(2)
        assert all(digest(p) == h for p, h in originals.items())
        tiers.locator("[data-tier-results]").click()
        results = page.locator(".archive-results[data-ready=true]")
        results.locator("[data-results-disks]").click()
        expect(results.locator(".results-disks section")).to_have_count(2)
        shot("14-archives", results, "nearest")
        results.locator("[data-results-release]").click()
        release = button(tiers, "确认移入废纸篓")
        expect(release).to_be_enabled(timeout=20000)
        assert all(p.is_file() for p in originals)
        details = tiers.locator(".tier-paths details").first
        details.locator("summary").click()
        expect(details).to_contain_text(str(peer))
        expect(details).to_contain_text(str(home))
        details.locator("summary").click()
        shot("15-release", tiers)
        release.click()
        expect(tiers.locator('[role="status"]')).to_contain_text("已移入废纸篓 4 项", timeout=30000)
        shot("16-trash", tiers)
        logs = api("cleanup/logs")["logs"]
        assert {Path(e["original_uri"]) for e in logs} == set(originals)
        for entry in logs:
            trash = Path(entry["trashed_uri"]).resolve()
            original = Path(entry["original_uri"])
            assert root in trash.parents and not original.exists() and digest(trash) == originals[original]
        verify_peers()
        tiers.locator("[data-tier-trash]").click()
        page.locator("[data-batch-preview]").click()
        restore = page.locator("dialog.batch-restore[open]")
        expect(restore.locator("[data-batch-confirm]")).to_be_enabled(timeout=20000)
        first = restore.locator("[data-batch-item] summary").first
        first.click()
        expect(restore.locator(".mono").first).to_be_visible()
        first.click()
        shot("17-restore", restore)
        restore.locator("[data-batch-confirm]").click()
        expect(restore.locator('[data-batch-result="4"]')).to_be_visible(timeout=30000)
        shot("18-done", restore)
        assert all(digest(p) == h for p, h in {**history, **originals}.items())
        verify_peers()
        assert not api("cleanup/batches")["batches"]
        assert not errors, errors
        assert [path for path, _ in writes if path.endswith(("/apply", "/restore"))] == [
            "/api/archive/existing/apply", "/api/archive/existing/apply",
            "/api/archive/tiers/apply", "/api/archive/tiers/run/apply",
            "/api/archive/tiers/run/apply", "/api/cleanup/batches/restore"]
        assert all(body.get("confirm") for path, body in writes if path.endswith(("/apply", "/restore")))
        print("PASS four restored originals, eight archive copies and three historical files", flush=True)
    except Exception:
        page.screenshot(path=str(out / f"{width}-error.png"))
        print(page.locator("body").inner_text()[-1350:])
        raise
    finally:
        page.close()


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    out = Path(os.environ["JOURNEY_SHOTS"])
    out.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as pw:
        for width, height in [(1040, 680), (880, 620)]:
            with TemporaryDirectory(prefix="rm-", dir="/tmp") as folder, TemporaryDirectory(
                    prefix=".rm-demo-", dir=os.environ["JOURNEY_PEER_PARENT"]) as extra:
                root, peer = Path(folder).resolve(), Path(extra).resolve()
                if root.stat().st_dev == peer.stat().st_dev:
                    raise RuntimeError("Select a separate test volume for the second peer.")
                with isolated_core(root) as base:
                    browser = pw.chromium.launch(headless=True)
                    journey(browser, base, root, peer, width, height, out)
                    browser.close()
