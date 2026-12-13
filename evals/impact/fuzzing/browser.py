"""Fresh headless browser, never CDP or a borrowed user profile."""
import os
from pathlib import Path


class Browser:
    def __init__(self, scratch, timeout_ms, subject=None):
        from playwright.sync_api import sync_playwright
        self.driver = sync_playwright().start()
        self.browser = None
        try:
            candidates = [Path(os.environ.get('PROGRAMFILES', 'C:/Program Files')) /
                          'Google/Chrome/Application/chrome.exe',
                          Path(os.environ.get('PROGRAMFILES(X86)', 'C:/Program Files (x86)')) /
                          'Microsoft/Edge/Application/msedge.exe']
            executable = next((str(path) for path in candidates if path.is_file()), None)
            options = {'executable_path': executable} if executable else {}
            self.browser = self.driver.chromium.launch(
                headless=True, downloads_path=str(scratch),
                args=['--disable-background-networking', '--disable-sync', '--no-first-run',
                      '--disable-background-timer-throttling', '--disable-renderer-backgrounding',
                      '--disable-backgrounding-occluded-windows'], **options)
            self.context = self.browser.new_context(accept_downloads=False, service_workers='block')
            self.context.route('**/*', lambda route: route.abort())
            self.context.route_web_socket('**/*', lambda socket: socket.close())
            self.page = self.context.new_page()
            self.page.set_default_timeout(timeout_ms)
            if subject is None:
                source = Path(__file__).with_name('workflow.html').read_text(encoding='utf8')
            else:
                from .subjects import entry_bytes
                source = entry_bytes(subject).decode('utf8')
            self.page.set_content(source)
            if subject is None and self.page.locator('body').get_attribute('data-fuzz-target') != 'disposable-v1':
                raise RuntimeError('browser target did not opt in')
        except BaseException:
            self.close()
            raise

    def act(self, action):
        op = action['op']
        if op == 'add':
            self.page.locator('#text').fill(action['text'])
            self.page.locator('#add').click()
        elif op in ('toggle', 'delete'):
            self.page.locator('#tasks > li').nth(action['index']).locator(
                f'button[data-action="{op}"]').click()
        elif op != 'undo' or self.page.locator('#undo').is_enabled():
            self.page.locator('#' + op).click()

    def observe(self):
        return self.page.evaluate('''() => ({
          tasks: Array.from(document.querySelectorAll('#tasks > li'), row =>
            [row.querySelector('span').textContent,
             row.querySelector('[data-action="toggle"]').getAttribute('aria-pressed') === 'true']),
          count: Number(document.querySelector('#count').textContent),
          undo: !document.querySelector('#undo').disabled,
          input: document.querySelector('#text').value
        })''')

    def act_subject(self, operation, value=None):
        locator = self.page.locator(operation['locator'])
        action = operation['action']
        if action == 'click':
            locator.click()
        elif action == 'fill':
            locator.fill(value)
        elif action == 'check':
            locator.check()
        elif action == 'uncheck':
            locator.uncheck()
        elif action == 'select':
            locator.select_option(value)
        else:
            raise ValueError('unsupported browser operation')

    def observe_subject(self, assertions):
        if self.page.url != 'about:blank':
            raise AssertionError('subject navigated outside its disposable document')
        values = []
        for assertion in assertions:
            locator = self.page.locator(assertion['locator'])
            prop = assertion['property']
            if prop == 'count':
                value = locator.count()
            elif prop == 'text':
                value = locator.inner_text()
            elif prop == 'value':
                value = locator.input_value()
            elif prop == 'checked':
                value = locator.is_checked()
            elif prop == 'enabled':
                value = locator.is_enabled()
            else:
                raise ValueError('unsupported browser observable')
            values.append(value)
        return values

    def close(self):
        try:
            if self.browser is not None:
                self.browser.close()
        finally:
            self.driver.stop()
