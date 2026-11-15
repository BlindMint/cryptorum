"""Run with python3 scripts/comic-reader-browser.py (requires Chromium and chromedriver)."""
import base64
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parents[1]
API_PORT, VITE_PORT, DRIVER_PORT = 6062, 5178, 9516
fail_pages = {3, 12}
checkpoints = []
requests = []
position = {'book_id': 1, 'file_id': 1, 'percent': 0, 'revision': 0, 'locators': {}}


class Mock(BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def do_GET(self): self.respond()
    def do_POST(self): self.respond()
    def do_PUT(self): self.respond()
    def do_DELETE(self): self.respond()

    def respond(self):
        global position
        path = urlparse(self.path).path
        body = self.rfile.read(int(self.headers.get('Content-Length', 0)))
        data, mime, status = {}, 'application/json', 200
        if path == '/api/auth/check':
            data = {'authenticated': True, 'auth_disabled': True, 'user_id': 999}
        elif path == '/api/books/navigation':
            data = {'book_id': 2}
        elif path.endswith('/files'):
            data = [{'id': 1, 'format': 'cbz'}]
        elif path.startswith('/api/books/') and path.rsplit('/', 1)[-1].isdigit():
            data = {'id': int(path.rsplit('/', 1)[1]), 'title': 'Reader fixture', 'series': 'Fixture Series', 'library_id': 1}
        elif path.endswith('/pages'):
            data = {'pages': 12}
        elif path.endswith('/reading-sessions'):
            position = {'book_id': int(path.split('/')[3]), 'file_id': 1, 'percent': 0, 'revision': 0, 'locators': {}}
            data = {'session': {'id': 'fixture'}, 'position': position}
        elif path.endswith('/position') and body:
            checkpoint = json.loads(body)
            checkpoints.append(checkpoint)
            position = {**position, 'percent': checkpoint['percent'], 'revision': position['revision'] + 1,
                        'locators': {'comic': {'revision': position['revision'] + 1, 'locator': checkpoint['locator']}}}
            data = {'position': position}
        elif path.endswith('/position'):
            data = {'position': position}
        elif '/page/' in path:
            page = int(path.rsplit('/', 1)[1])
            requests.append(page)
            if page in fail_pages:
                status, data = 503, {'error': 'Fixture failure'}
            else:
                width, height = (1800, 900) if page == 4 else (600, 5000) if page == 5 else (1200, 1800)
                mime = 'image/svg+xml'
                color = '#050505' if page % 2 else '#fafafa'
                data = f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}"><rect width="100%" height="100%" fill="{color}"/><text x="30" y="60" fill="red" font-size="40">{page}</text></svg>'.encode()
        if not isinstance(data, bytes): data = json.dumps(data).encode()
        self.send_response(status)
        self.send_header('Content-Type', mime)
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        try: self.wfile.write(data)
        except (BrokenPipeError, ConnectionResetError): pass


def driver_request(path, data=None, method=None):
    payload = json.dumps(data).encode() if data is not None else None
    request = urllib.request.Request(f'http://127.0.0.1:{DRIVER_PORT}{path}', payload,
                                     {'Content-Type': 'application/json'}, method=method)
    try:
        with urllib.request.urlopen(request) as response:
            value = json.load(response)['value']
    except urllib.error.HTTPError as error:
        raise AssertionError(error.read().decode()) from error
    if isinstance(value, dict) and 'error' in value: raise AssertionError(value)
    return value


def await_service(url):
    deadline = time.time() + 30
    while time.time() < deadline:
        try:
            urllib.request.urlopen(url).close()
            return
        except (urllib.error.URLError, OSError): time.sleep(0.1)
    raise AssertionError(f'Service did not start: {url}')


processes = []
server = ThreadingHTTPServer(('127.0.0.1', API_PORT), Mock)
threading.Thread(target=server.serve_forever, daemon=True).start()
session = None
try:
    with tempfile.TemporaryDirectory(prefix='comic-reader-browser-') as temporary:
        config = Path(temporary) / 'vite.config.mjs'
        config.write_text(f"import config from {json.dumps(str(ROOT / 'vite.config.ts'))}; config.server.proxy['/api']='http://127.0.0.1:{API_PORT}'; export default config;")
        log = open(Path(temporary) / 'services.log', 'w')
        for command in [['chromedriver', f'--port={DRIVER_PORT}'],
                        ['node', str(ROOT / 'node_modules/vite/bin/vite.js'), '--config', str(config), '--host', '127.0.0.1', '--port', str(VITE_PORT), '--strictPort']]:
            processes.append(subprocess.Popen(command, cwd=ROOT, stdout=log, stderr=log, start_new_session=True))
        await_service(f'http://127.0.0.1:{DRIVER_PORT}/status')
        await_service(f'http://127.0.0.1:{VITE_PORT}')
        binary = shutil.which('chromium-browser') or shutil.which('chromium') or shutil.which('google-chrome')
        session = driver_request('/session', {'capabilities': {'alwaysMatch': {'browserName': 'chrome',
            'goog:loggingPrefs': {'browser': 'ALL'}, 'goog:chromeOptions': {'binary': binary,
            'args': ['--headless', '--no-sandbox', '--disable-dev-shm-usage']}}}})['sessionId']

        def cmd(path, data=None): return driver_request('/session/' + session + path, data)
        def js(script): return cmd('/execute/sync', {'script': script, 'args': []})
        def wait(expression, seconds=8):
            deadline = time.time() + seconds
            while time.time() < deadline:
                if js('return ' + expression): return
                time.sleep(.02)
            raise AssertionError(expression + '\n' + str(js('return document.body.innerText.slice(0,1800)')))
        def click(selector): js(f'document.querySelector({json.dumps(selector)}).click()')
        def cdp(command, params): return cmd('/goog/cdp/execute', {'cmd': command, 'params': params})
        def touch(kind, x, y=420):
            cdp('Input.dispatchTouchEvent', {'type': kind, 'touchPoints': [] if kind == 'touchEnd' else [{'x': x, 'y': y}]})
        def tap(x, y=420): touch('touchStart', x, y); touch('touchEnd', x, y)
        def key(name): js(f'window.dispatchEvent(new KeyboardEvent("keydown",{{key:{json.dumps(name)},bubbles:true}}))')
        def seek(page):
            click('[title="Pages"]')
            click(f'.thumbnail-item:nth-child({page})')
            wait(f'document.querySelector(".comic-slide[data-active=true]")?.dataset.pages.split(",").includes("{page}")')
            wait('(()=>{let c=document.querySelector(".comic-pager"),s=document.querySelector(".comic-slide[data-active=true]");if(!c||!s)return false;let cr=c.getBoundingClientRect(),sr=s.getBoundingClientRect();return Math.abs(getComputedStyle(c).direction==="rtl"?sr.right-cr.right:sr.left-cr.left)<=.51})()')
        def configure(patch):
            js('let s=JSON.parse(localStorage.getItem("readerSettings")||"{}");s.cbx={...s.cbx,...' + json.dumps(patch) + '};localStorage.setItem("readerSettings",JSON.stringify(s))')
            cmd('/refresh', {})
            wait('document.querySelector(".comic-pager img, .strip-page img")?.complete')
            time.sleep(.3)

        cdp('Emulation.setDeviceMetricsOverride', {'width': 390, 'height': 844, 'deviceScaleFactor': 1, 'mobile': True})
        cdp('Emulation.setTouchEmulationEnabled', {'enabled': True})
        cmd('/url', {'url': f'http://127.0.0.1:{VITE_PORT}/reader/cbx/1?format=cbz'})
        wait('document.querySelector(".comic-pager img")?.complete')
        wait('document.querySelector(`.comic-image[data-page="3"] button`)')
        assert js('return document.querySelectorAll(".comic-pager img").length') <= 5
        assert js('return document.querySelectorAll(".thumbnail-image[src]").length') == 0
        assert js('return !!document.querySelector(".comic-pager")')
        fail_pages.remove(3)
        click('.comic-image[data-page="3"] button')
        wait('document.querySelector(`.comic-image[data-page="3"]`)?.dataset.imageState==="ready"')
        print('PASS: background failure/retry, bounded sources and deferred thumbnails', flush=True)

        tap(190); time.sleep(.08); tap(190)
        wait('Number(document.querySelector(".comic-slide[data-active=true] .page-viewer").style.zoom)>1')
        assert js('return visualViewport.scale') == 1
        before = js('return document.querySelector(".comic-slide[data-active=true] .comic-page-pan").scrollLeft')
        key('ArrowRight'); time.sleep(.4)
        assert js('return document.querySelector(".comic-slide[data-active=true]").dataset.pages') == '1'
        assert js('return document.querySelector(".comic-slide[data-active=true] .comic-page-pan").scrollLeft') > before
        print('PASS: double-tap zoom and pan-before-turn', flush=True)
        click('[title="Fit page"]')
        click('[title="Settings"]')
        js('[...document.querySelectorAll("button")].find(b=>b.textContent.trim()==="Show tap zones").click()')
        wait('document.querySelectorAll(".tap-zone").length===3')
        click('.tap-guide')
        assert js('return !!document.querySelector(".comic-pager")')
        print('PASS: tap guide', flush=True)

        seek(12)
        wait('document.querySelector(`.comic-image[data-page="12"] button`)')
        assert not any(checkpoint.get('reached_end') for checkpoint in checkpoints)
        fail_pages.remove(12)
        click('.comic-image[data-page="12"] button')
        wait('document.querySelector(`.comic-image[data-page="12"]`)?.dataset.imageState==="ready"')
        time.sleep(.2)
        assert any(checkpoint.get('reached_end') for checkpoint in checkpoints)
        wait('document.querySelector(".next-button")')
        print('PASS: final-page readiness gates completion and series continuation', flush=True)

        for rtl in [False, True]:
            configure({'readingDirection': 'rtl' if rtl else 'ltr', 'pageSpread': 'off'})
            js('document.querySelector(".comic-pager").style.cssText="width:calc(100% - 0.5px);flex:none"')
            assert js('return document.querySelector(".comic-pager").getBoundingClientRect().width%1') != 0
            for page in [8, 2, 10]:
                seek(page); time.sleep(.4)
                offset = js('let c=document.querySelector(".comic-pager").getBoundingClientRect(),s=document.querySelector(".comic-slide[data-active=true]").getBoundingClientRect();return Math.abs(' + ('s.right-c.right' if rtl else 's.left-c.left') + ')')
                assert offset <= .51, (rtl, page, offset)
            seek(8)
            key('ArrowLeft' if rtl else 'ArrowRight')
            time.sleep(.55)
            assert js('return document.querySelector(".comic-slide[data-active=true]").dataset.pages') == '9'
            offset = js('let c=document.querySelector(".comic-pager").getBoundingClientRect(),s=document.querySelector(".comic-slide[data-active=true]").getBoundingClientRect();return Math.abs(' + ('s.right-c.right' if rtl else 's.left-c.left') + ')')
            assert offset <= .51, (rtl, 'animated arrival', offset)
            # A fresh swipe overrides the late part of an animated turn, including reversal.
            for reverse in [False, True]:
                seek(8)
                key('ArrowLeft' if rtl else 'ArrowRight')
                wait('Math.abs(document.querySelector(".comic-pager").scrollLeft)>=document.querySelector(".comic-pager").getBoundingClientRect().width*7.8')
                xs = [80, 120, 170, 220, 270, 320] if rtl != reverse else [310, 270, 220, 170, 120, 70]
                touch('touchStart', xs[0])
                for x in xs[1:]:
                    touch('touchMove', x); time.sleep(.015)
                touch('touchEnd', xs[-1])
                expected = '8' if reverse else '10'
                wait(f'document.querySelector(".comic-slide[data-active=true]")?.dataset.pages==="{expected}"')
                time.sleep(.2)
                offset = js('let c=document.querySelector(".comic-pager").getBoundingClientRect(),s=document.querySelector(".comic-slide[data-active=true]").getBoundingClientRect();return Math.abs(' + ('s.right-c.right' if rtl else 's.left-c.left') + ')')
                assert offset <= .51, (rtl, 'interrupted arrival', offset)
        print('PASS: late-glide interruption and reversal in LTR/RTL', flush=True)
        print('PASS: fractional-width frame alignment without accumulated overscroll', flush=True)

        configure({'readingDirection': 'ltr', 'pageSpread': 'even', 'widePagesAlone': True})
        seek(4)
        wait('document.querySelector(".comic-slide[data-active=true]")?.dataset.pages==="4"')
        print('PASS: wide source image stands alone in a spread', flush=True)
        fail_pages.add(11)
        checkpoints.clear()
        seek(12)
        wait('document.querySelector(`.comic-image[data-page="11"] button`)')
        time.sleep(.1)
        assert not any(checkpoint.get('reached_end') for checkpoint in checkpoints)
        fail_pages.remove(11)
        click('.comic-image[data-page="11"] button')
        wait('document.querySelector(`.comic-image[data-page="11"]`)?.dataset.imageState==="ready"')
        time.sleep(.2)
        assert any(checkpoint.get('reached_end') for checkpoint in checkpoints)
        print('PASS: both sides of the final spread must load before completion', flush=True)
        configure({'scrollMode': 'infinite', 'fitMode': 'fit-width', 'stripGap': 0, 'stripStep': 75})
        wait('document.querySelector(".long-strip")?.scrollHeight>document.querySelector(".long-strip")?.clientHeight')
        assert js('return getComputedStyle(document.querySelector(".strip-content")).gap') == '0px'
        js('document.querySelector(".long-strip").scrollTop=0')
        time.sleep(.3)
        key('ArrowRight'); time.sleep(.5)
        distance = js('return document.querySelector(".long-strip").scrollTop')
        height = js('return document.querySelector(".long-strip").clientHeight')
        assert abs(distance - height * .75) < 3, (distance, height)
        print('PASS: gapless vertical reading and overlapping viewport steps', flush=True)
        # Series choices persist across issues; the explicit issue snapshot wins.
        click('[title="Settings"]')
        js('[...document.querySelectorAll(".right-sidebar label")].find(e=>e.textContent.includes("Remember reading settings for Fixture Series")).querySelector("input").click()')
        js('[...document.querySelectorAll("button")].find(b=>b.textContent.trim()==="Right to left").click()')
        assert js('return JSON.parse(localStorage.getItem("readerSettings")).comicSeriesOverrides["Fixture Series"].readingDirection') == 'rtl'
        assert js('return JSON.parse(localStorage.getItem("readerSettings")).cbx.readingDirection') == 'ltr'
        click('[title="Settings"]')
        configure({'scrollMode': 'paginated', 'fitMode': 'fit-page', 'pageSpread': 'off'})
        # The series snapshot still selects continuous mode; disable it to test continuation separately.
        js('let s=JSON.parse(localStorage.getItem("readerSettings"));s.comicSeriesOverrides={};localStorage.setItem("readerSettings",JSON.stringify(s))')
        cmd('/refresh', {})
        wait('document.querySelector(".comic-pager img")?.complete')
        seek(12)
        wait('document.querySelector(".next-button")')
        click('.next-button')
        click('.next-issue .accent-action')
        wait('location.pathname==="/reader/cbx/2"')
        wait('document.querySelector(".comic-pager img")?.complete')
        assert js('return document.querySelector(".comic-slide[data-active=true]").dataset.pages') == '1'
        print('PASS: series settings persistence and explicit next-issue navigation', flush=True)
        for mobile, width, height in [(True, 390, 844), (False, 1440, 1000)]:
            cdp('Emulation.setDeviceMetricsOverride', {'width': width, 'height': height, 'deviceScaleFactor': 1, 'mobile': mobile})
            for mode, label in [('fit-page', 'Fit page'), ('fit-width', 'Fit width'), ('fit-height', 'Fit height'), ('actual-size', 'Actual size')]:
                if mode in ['actual-size', 'fit-height']:
                    # Height and actual-size modes are available in the page-size settings.
                    click('[title="Settings"]')
                    js('[...document.querySelectorAll(".right-sidebar button")].find(b=>b.textContent.trim()===' + json.dumps('Actual Size' if mode == 'actual-size' else 'Fit Height') + ').click()')
                    click('[title="Settings"]')
                else:
                    click(f'[title="{label}"]')
                time.sleep(.15)
                geometry = js('let p=document.querySelector(".comic-slide[data-active=true] .page-image"),v=document.querySelector(".comic-pager");return [p.getBoundingClientRect().width,p.getBoundingClientRect().height,v.clientWidth,v.clientHeight]')
                w, h, vw, vh = geometry
                assert w > 0 and h > 0, (mobile, mode, geometry)
                if mode == 'fit-width': assert abs(w-vw) <= 1, geometry
                if mode == 'fit-height': assert abs(h-vh) <= 1, geometry
                if mode == 'actual-size': assert abs(w-1200) <= 1 and abs(h-1800) <= 1, geometry
        print('PASS: desktop/mobile page-size geometry', flush=True)
        errors = [entry for entry in cmd('/log', {'type': 'browser'}) if entry['source'] == 'javascript' and entry['level'] == 'SEVERE']
        assert not errors, errors
        Path('/tmp/cryptorum-mihon-reader.png').write_bytes(base64.b64decode(cmd('/screenshot')))
except Exception:
    if session:
        try:
            print(js('return {url:location.href,text:document.body.innerText.slice(0,1800)}'), flush=True)
            print(cmd('/log', {'type': 'browser'})[-8:], flush=True)
            Path('/tmp/cryptorum-comic-regression-failure.png').write_bytes(base64.b64decode(cmd('/screenshot')))
        except Exception: pass
    raise
finally:
    if session:
        try: driver_request('/session/' + session, method='DELETE')
        except Exception: pass
    server.shutdown()
    for process in processes:
        try: os.killpg(process.pid, signal.SIGTERM)
        except ProcessLookupError: pass
    for process in processes: process.wait(timeout=10)
