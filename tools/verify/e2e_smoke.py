#!/usr/bin/env python3
"""Self-contained Playwright E2E smoke test for ektevalgomat.

Builds ./cmd/server to a temporary binary (unless --binary or --base-url is
supplied), runs it locally on 127.0.0.1 with an ephemeral free port, executes
mobile (375x812) and desktop (1280x800) Chromium assertions across core routes
and interactive flows, and cleanly terminates the server on exit.

Usage:
  python3 tools/verify/e2e_smoke.py
  python3 tools/verify/e2e_smoke.py --binary /path/to/server
  python3 tools/verify/e2e_smoke.py --base-url http://127.0.0.1:8080
"""

from __future__ import annotations

import argparse
import os
import re
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

from playwright.sync_api import Page, sync_playwright

REPO_ROOT = Path(__file__).resolve().parents[2]

ROUTES = (
    "/",
    "/utsagn/1",
    "/utsagn/12",
    "/budsjett",
    "/folg-pengene",
    "/sagt-og-stemt",
    "/penger",
    "/makt",
    "/na",
    "/personer",
    "/person/ABIR",
    "/person/B%C3%85H",
    "/person/NA",
    "/metode",
    "/resultat",
)

VIEWPORTS = (
    ("mobile", {"width": 375, "height": 812}),
    ("desktop", {"width": 1280, "height": 800}),
)

RAW_EV_ID_RE = re.compile(r"\bev-\d{4}-")


def find_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def wait_for_server(base_url: str, proc: subprocess.Popen[str] | None, timeout_s: float) -> None:
    deadline = time.monotonic() + timeout_s
    last_err: Exception | None = None
    while time.monotonic() < deadline:
        if proc is not None and proc.poll() is not None:
            stdout, stderr = proc.communicate(timeout=2)
            raise RuntimeError(
                f"server exited early with code {proc.returncode}\n"
                f"stdout:\n{stdout}\nstderr:\n{stderr}"
            )
        try:
            with urllib.request.urlopen(f"{base_url}/", timeout=2.0) as resp:
                if resp.status == 200:
                    return
        except Exception as exc:  # noqa: BLE001
            last_err = exc
        time.sleep(0.15)
    raise RuntimeError(f"timed out waiting for {base_url}/ (last error: {last_err})")


def check_route_health(page: Page, base_url: str, route: str, label: str) -> None:
    console_errors: list[str] = []
    page_errors: list[str] = []
    failed_requests: list[str] = []
    http_errors: list[str] = []

    def on_console(msg: Any) -> None:
        if msg.type == "error":
            console_errors.append(msg.text)

    def on_pageerror(err: Any) -> None:
        page_errors.append(str(err))

    def on_requestfailed(req: Any) -> None:
        failed_requests.append(f"{req.method} {req.url} ({req.failure})")

    def on_response(resp: Any) -> None:
        if resp.status >= 400:
            http_errors.append(f"{resp.status} {resp.url}")

    page.on("console", on_console)
    page.on("pageerror", on_pageerror)
    page.on("requestfailed", on_requestfailed)
    page.on("response", on_response)

    try:
        resp = page.goto(f"{base_url}{route}", wait_until="networkidle")
        assert resp is not None, f"[{label}] {route}: no HTTP response"
        assert resp.status == 200, f"[{label}] {route}: expected HTTP 200, got {resp.status}"

        overflow = page.evaluate(
            """() => ({
                scrollWidth: document.documentElement.scrollWidth,
                innerWidth: window.innerWidth,
            })"""
        )
        assert overflow["scrollWidth"] <= overflow["innerWidth"], (
            f"[{label}] {route}: horizontal overflow "
            f"(scrollWidth={overflow['scrollWidth']} > innerWidth={overflow['innerWidth']})"
        )

        assert not console_errors, f"[{label}] {route}: console errors: {console_errors}"
        assert not page_errors, f"[{label}] {route}: uncaught page errors: {page_errors}"
        assert not failed_requests, f"[{label}] {route}: failed requests: {failed_requests}"
        assert not http_errors, f"[{label}] {route}: HTTP >=400 sub-responses: {http_errors}"
    finally:
        page.remove_listener("console", on_console)
        page.remove_listener("pageerror", on_pageerror)
        page.remove_listener("requestfailed", on_requestfailed)
        page.remove_listener("response", on_response)


def check_mobile_front_page(page: Page, base_url: str) -> None:
    page.goto(f"{base_url}/", wait_until="networkidle")

    header_box = page.locator("header.site").bounding_box()
    assert header_box is not None, "[mobile] /: header.site not rendered"
    assert header_box["height"] <= 140.0, (
        f"[mobile] /: header.site height {header_box['height']:.1f}px exceeds 140px"
    )

    utforsk = page.locator("header.site").get_by_text("Utforsk", exact=True)
    assert utforsk.is_visible(), "[mobile] /: Utforsk navigation control is not visible"

    start_link = page.locator("a.start-link", has_text="Start valgomaten")
    assert start_link.is_visible(), "[mobile] /: Start valgomaten CTA is not visible"
    start_box = start_link.bounding_box()
    assert start_box is not None, "[mobile] /: Start valgomaten has no bounding box"
    start_bottom = start_box["y"] + start_box["height"]
    assert start_bottom < 812.0, (
        f"[mobile] /: Start valgomaten bottom {start_bottom:.1f}px is below mobile fold (812px)"
    )

    heading_levels: list[dict[str, Any]] = page.evaluate(
        """() => {
            const out = [];
            for (const el of document.querySelectorAll('h1, h2, h3, h4, h5, h6')) {
                const style = window.getComputedStyle(el);
                if (style.display === 'none' || style.visibility === 'hidden') continue;
                const closedDetails = el.closest('details:not([open])');
                if (closedDetails && !el.closest('summary')) continue;
                const rect = el.getBoundingClientRect();
                if (rect.width === 0 && rect.height === 0) continue;
                out.push({
                    level: parseInt(el.tagName.slice(1), 10),
                    text: (el.textContent || '').trim().slice(0, 60),
                });
            }
            return out;
        }"""
    )
    assert heading_levels, "[mobile] /: no visible headings found"
    assert heading_levels[0]["level"] == 1, (
        f"[mobile] /: first visible heading is h{heading_levels[0]['level']}, expected h1"
    )
    for prev, curr in zip(heading_levels, heading_levels[1:]):
        assert curr["level"] - prev["level"] <= 1, (
            f"[mobile] /: skipped heading level h{prev['level']} ({prev['text']!r}) "
            f"-> h{curr['level']} ({curr['text']!r})"
        )


def check_mobile_transparency_track(page: Page, base_url: str) -> None:
    console_errors: list[str] = []
    page_errors: list[str] = []
    failed_requests: list[str] = []
    http_errors: list[str] = []

    def on_console(msg: Any) -> None:
        if msg.type == "error":
            console_errors.append(msg.text)

    def on_pageerror(err: Any) -> None:
        page_errors.append(str(err))

    def on_requestfailed(req: Any) -> None:
        failed_requests.append(f"{req.method} {req.url} ({req.failure})")

    def on_response(resp: Any) -> None:
        if resp.status >= 400:
            http_errors.append(f"{resp.status} {resp.url}")

    page.on("console", on_console)
    page.on("pageerror", on_pageerror)
    page.on("requestfailed", on_requestfailed)
    page.on("response", on_response)

    try:
        page.goto(f"{base_url}/", wait_until="networkidle")
        page.evaluate("() => { localStorage.clear(); sessionStorage.clear(); }")
        page.reload(wait_until="networkidle")

        track_btn = page.locator("button.quiz-track-btn", has_text="Åpenhet og penger")
        assert track_btn.is_visible(), "[mobile] track: Åpenhet og penger button not visible"
        track_btn.click()

        for idx in range(5):
            answer_btn = page.locator("#quiz-region .scale button:not(.scale-skip)").first
            answer_btn.wait_for(state="visible", timeout=5000)
            if idx < 4:
                answer_btn.click()
                next_btn = page.locator("#quiz-nav button.quiz-next")
                next_btn.wait_for(state="visible", timeout=5000)
                next_btn.click()
            else:
                with page.expect_response(
                    lambda r: r.request.method == "POST" and r.url.endswith("/api/event"),
                    timeout=5000,
                ) as event_resp_info:
                    answer_btn.click()
                assert event_resp_info.value.status == 204, (
                    f"[mobile] track: expected HTTP 204 from POST /api/event, got {event_resp_info.value.status}"
                )

        banner = page.locator("#quiz-complete-banner")
        banner.wait_for(state="visible", timeout=5000)
        assert banner.is_visible(), "[mobile] track: #quiz-complete-banner not visible after 5 answers"

        resp = page.goto(f"{base_url}/resultat", wait_until="networkidle")
        assert resp is not None and resp.status == 200, "[mobile] track: /resultat did not return 200"

        body_text = page.locator("main").inner_text()
        assert "5 av 5" in body_text, (
            "[mobile] track: /resultat missing '5 av 5' unlocked transparency result"
        )
        assert "for tynt grunnlag" not in body_text.lower(), (
            "[mobile] track: /resultat unexpectedly showed <10 thin-sample blocker"
        )
        assert "svar på minst 10" not in body_text.lower(), (
            "[mobile] track: /resultat unexpectedly showed <10 minimum blocker"
        )

        money_root = page.locator("#result-money-root")
        money_root.wait_for(state="visible", timeout=5000)
        money_text = money_root.inner_text().strip()
        assert len(money_text) > 50, (
            f"[mobile] track: #result-money-root too short ({len(money_text)} chars): {money_text!r}"
        )

        overflow = page.evaluate(
            "() => document.documentElement.scrollWidth <= window.innerWidth"
        )
        assert overflow, "[mobile] track: /resultat has horizontal overflow after answering track"

        assert not console_errors, f"[mobile] track: console errors: {console_errors}"
        assert not page_errors, f"[mobile] track: uncaught page errors: {page_errors}"
        assert not failed_requests, f"[mobile] track: failed requests: {failed_requests}"
        assert not http_errors, f"[mobile] track: HTTP >=400 sub-responses: {http_errors}"
    finally:
        page.remove_listener("console", on_console)
        page.remove_listener("pageerror", on_pageerror)
        page.remove_listener("requestfailed", on_requestfailed)
        page.remove_listener("response", on_response)


def check_sagt_og_stemt(page: Page, base_url: str, label: str) -> None:
    page.goto(f"{base_url}/sagt-og-stemt", wait_until="networkidle")

    details = page.locator("details.ss-koblet-details")
    assert details.count() == 1, (
        f"[{label}] /sagt-og-stemt: expected 1 details.ss-koblet-details, got {details.count()}"
    )
    is_open = details.evaluate("el => el.open")
    assert is_open is False, (
        f"[{label}] /sagt-og-stemt: details.ss-koblet-details must be closed by default"
    )

    coded_count = page.evaluate(
        """() => {
            const cards = Array.from(document.querySelectorAll('article.ss-card'));
            return cards.filter(c => !c.closest('details.ss-koblet-details')).length;
        }"""
    )
    assert coded_count > 0, (
        f"[{label}] /sagt-og-stemt: expected visible coded cards outside details.ss-koblet-details"
    )
    first_coded = page.locator("section .ss-list > article.ss-card").first
    assert first_coded.is_visible(), f"[{label}] /sagt-og-stemt: first coded card is not visible"

    visible_text = page.locator("body").inner_text()
    ev_match = RAW_EV_ID_RE.search(visible_text)
    assert ev_match is None, (
        f"[{label}] /sagt-og-stemt: leaked raw internal evidence ID prefix {ev_match.group(0)!r}"
    )
    assert '«"' not in visible_text, (
        f"[{label}] /sagt-og-stemt: leaked double-quoted opening guillemet '«\"' in visible text"
    )


def check_person_sticky_clearance(page: Page, base_url: str, label: str) -> None:
    def wait_for_scroll_settle(require_scrolled: bool = False) -> None:
        prev_y = None
        for _ in range(30):
            cur_y = page.evaluate("() => window.scrollY")
            if require_scrolled and cur_y < 5:
                page.wait_for_timeout(80)
                continue
            if prev_y is not None and abs(cur_y - prev_y) < 0.5:
                return
            prev_y = cur_y
            page.wait_for_timeout(80)

    # 1. Clicking a .person-jump-links anchor must clear .sticky-context.
    page.goto(f"{base_url}/person/B%C3%85H", wait_until="networkidle")
    jump = page.locator('.person-jump-links a[href="#stemmegivning"]')
    assert jump.is_visible(), f"[{label}] /person/B%C3%85H: jump link #stemmegivning not visible"
    jump.click()
    wait_for_scroll_settle(require_scrolled=True)

    metrics = page.evaluate(
        """() => {
            const sticky = document.querySelector('.sticky-context').getBoundingClientRect();
            const target = document.querySelector('#stemmegivning').getBoundingClientRect();
            return {
                stickyTop: sticky.top,
                stickyBottom: sticky.bottom,
                targetTop: target.top,
            };
        }"""
    )
    assert metrics["stickyTop"] <= 1.0, (
        f"[{label}] /person/B%C3%85H#stemmegivning: expected sticky-context pinned at top, got top={metrics['stickyTop']:.1f}"
    )
    assert metrics["targetTop"] >= metrics["stickyBottom"] - 0.5, (
        f"[{label}] /person/B%C3%85H#stemmegivning: section top {metrics['targetTop']:.1f}px "
        f"covered by sticky-context bottom {metrics['stickyBottom']:.1f}px"
    )

    # 2. Direct fragment load to #dossier must also clear .sticky-context when pinned.
    page.goto("about:blank")
    page.goto(f"{base_url}/person/B%C3%85H#dossier", wait_until="networkidle")
    wait_for_scroll_settle()
    dossier = page.evaluate(
        """() => {
            const sticky = document.querySelector('.sticky-context').getBoundingClientRect();
            const target = document.querySelector('#dossier').getBoundingClientRect();
            return {
                stickyTop: sticky.top,
                stickyBottom: sticky.bottom,
                targetTop: target.top,
            };
        }"""
    )
    assert dossier["stickyTop"] <= 1.0, (
        f"[{label}] /person/B%C3%85H#dossier: expected sticky-context pinned at top, got top={dossier['stickyTop']:.1f}"
    )
    assert dossier["targetTop"] >= dossier["stickyBottom"] - 0.5, (
        f"[{label}] /person/B%C3%85H#dossier: hero top {dossier['targetTop']:.1f}px "
        f"covered by sticky-context bottom {dossier['stickyBottom']:.1f}px"
    )


def check_na_and_person_na(page: Page, base_url: str, label: str) -> None:
    page.goto(f"{base_url}/na", wait_until="networkidle")
    na_text = page.locator("main").inner_text()
    for want in (
        "Hva skjer nå på Stortinget",
        "1. Siste delte voteringer",
        "2. Siste avvik fra partilinjen",
        "3. Nye forslag og skriftlige spørsmål",
        "4. Siste kontrollrapporter fra Riksrevisjonen",
        "5. Endringer i Stortingets vervregister",
    ):
        assert want in na_text, f"[{label}] /na missing {want!r}"
    assert page.locator(".na-vote-card").count() == 25, (
        f"[{label}] /na expected 25 .na-vote-card items"
    )

    page.goto(f"{base_url}/person/NA", wait_until="networkidle")
    person_text = page.locator("main").inner_text()
    for want in (
        "Nikolai Astrup",
        "Sammenfall mellom registrerte verv, høringer og partibidrag",
        "Pactum Sigma AS",
        "Registrerte avvik fra partilinjen i sesjonen 2026-2027",
    ):
        assert want in person_text, f"[{label}] /person/NA missing {want!r}"


def check_404(page: Page, base_url: str) -> None:
    resp = page.goto(f"{base_url}/nonexistent-404-smoke", wait_until="domcontentloaded")
    assert resp is not None, "404 check: no HTTP response"
    assert resp.status == 404, f"404 check: expected HTTP 404, got {resp.status}"
    content_type = resp.headers.get("content-type", "")
    assert "text/html" in content_type.lower(), (
        f"404 check: expected text/html Content-Type, got {content_type!r}"
    )
    body_text = page.locator("body").inner_text()
    assert "Siden finnes ikke" in body_text, (
        "404 check: expected 'Siden finnes ikke' in 404 HTML page"
    )


def run_suite(base_url: str) -> None:
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        try:
            for label, viewport in VIEWPORTS:
                context = browser.new_context(viewport=viewport)
                page = context.new_page()
                try:
                    for route in ROUTES:
                        check_route_health(page, base_url, route, label)
                        print(f"  PASS [{label:7s}] {route} (200, 0 errors, 0 overflow)")

                    check_sagt_og_stemt(page, base_url, label)
                    print(f"  PASS [{label:7s}] /sagt-og-stemt (koblet collapsed, coded visible, clean text)")

                    check_person_sticky_clearance(page, base_url, label)
                    print(f"  PASS [{label:7s}] /person/B%C3%85H (#dossier & #stemmegivning clear .sticky-context)")

                    check_na_and_person_na(page, base_url, label)
                    print(f"  PASS [{label:7s}] /na & /person/NA (sections, headings, cross-register & deviations)")

                    if label == "mobile":
                        check_mobile_front_page(page, base_url)
                        print("  PASS [mobile ] / layout (header<=140px, Utforsk, CTA above fold, headings)")

                        check_mobile_transparency_track(page, base_url)
                        print("  PASS [mobile ] Åpenhet og penger 5/5 -> /resultat unlocked + money card")
                finally:
                    context.close()

            ctx_404 = browser.new_context(viewport={"width": 375, "height": 812})
            try:
                check_404(ctx_404.new_page(), base_url)
                print("  PASS [404    ] /nonexistent-404-smoke (404 text/html, 'Siden finnes ikke')")
            finally:
                ctx_404.close()
        finally:
            browser.close()


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Playwright E2E smoke test for ektevalgomat.")
    parser.add_argument(
        "--base-url",
        default=None,
        help="Use an already-running server URL instead of building/starting ./cmd/server.",
    )
    parser.add_argument(
        "--binary",
        type=Path,
        default=None,
        help="Use an existing compiled server binary instead of running `go build`.",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=20.0,
        help="Server startup timeout in seconds (default: 20).",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)

    if args.base_url:
        base_url = args.base_url.rstrip("/")
        print(f"Running E2E smoke suite against {base_url}")
        run_suite(base_url)
        print("E2E smoke suite PASSED.")
        return 0

    tmp_dir_ctx = tempfile.TemporaryDirectory(prefix="ekv-e2e-") if args.binary is None else None
    proc: subprocess.Popen[str] | None = None
    try:
        if args.binary is not None:
            binary_path = args.binary.resolve()
        else:
            assert tmp_dir_ctx is not None
            binary_path = Path(tmp_dir_ctx.name) / "ektevalgomat-server"
            print(f"Building ./cmd/server -> {binary_path}")
            subprocess.run(
                ["go", "build", "-o", str(binary_path), "./cmd/server"],
                cwd=REPO_ROOT,
                check=True,
            )

        port = find_free_port()
        base_url = f"http://127.0.0.1:{port}"
        env = os.environ.copy()
        env["ADDR"] = "127.0.0.1"
        env["PORT"] = str(port)

        print(f"Starting server on {base_url}")
        proc = subprocess.Popen(
            [str(binary_path)],
            cwd=REPO_ROOT,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        wait_for_server(base_url, proc, timeout_s=args.timeout)
        run_suite(base_url)
        print("E2E smoke suite PASSED.")
        return 0
    finally:
        if proc is not None:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=5)
        if tmp_dir_ctx is not None:
            tmp_dir_ctx.cleanup()


if __name__ == "__main__":
    sys.exit(main())
