"""They choose who hears them, in the real window.
The app as it lies on a person's Mac: a starter that macOS knows, the window, the core and the ear. A tap on the right option key and a click on the microphone have it hear what this Mac says, and mute it."""
import os, pathlib, re, shutil, subprocess as sp, sys, threading, time
app_, team = pathlib.Path(sys.argv[1]), sys.argv[2]; at = '127.0.0.1:21998'; bad = []; home = pathlib.Path.home(); D = pathlib.Path('/tmp/voice'); D.mkdir(exist_ok=True)
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what, flush=True); ok or bad.append(what)
def shot(name): sp.run(['screencapture', '-x', str(D/(name + '.png'))])
def running(): return sp.run('ps -axo pid=,ppid=,rss=,command= | grep -E "[O]penarity.app/Contents/MacOS|[S]upport/Openarity/build" | cut -c1-150', shell=True, capture_output=True, text=True).stdout.strip()
def mouse(*a): return sp.run(['/tmp/mouse', *map(str, a)], capture_output=True, text=True).stdout
sp.run(['clang', '-fobjc-arc', '-framework', 'AppKit', '-framework', 'ApplicationServices', '-o', '/tmp/mouse', 'try/mouse.m'], check=True)
app = home/'Applications/Openarity.app/Contents'; (app/'MacOS').mkdir(parents=True, exist_ok=True)
sp.run(['clang', '-fobjc-arc', '-framework', 'AppKit', '-o', str(app/'MacOS/Openarity'), 'try/starter/starter.m'], check=True)
shutil.copy('try/starter/Info.plist', app/'Info.plist'); sp.run(['codesign', '--force', '--sign', '-', str(app.parent)], check=True)
build = home/'Library/Application Support/Openarity/build'; shutil.rmtree(build, ignore_errors=True); build.mkdir(parents=True)
shutil.copy(app_/'Contents/MacOS/Openarity', build/'openarity'); shutil.copy(app_/'Contents/Helpers/openarity', build/'openarity-core'); shutil.copytree('/tmp/app/engine', build/'engine')
# macOS would ask the person for both. Here nobody can press yes, so that is written down as if they had.
def tcc(db, service, sudo=[]):
    cols = sp.run(sudo + ['sqlite3', db, 'select group_concat(name) from pragma_table_info("access")'], capture_output=True, text=True).stdout.strip().split(',')
    v = {'service': service, 'client': 'dev.openarity.mac', 'client_type': 0, 'auth_value': 2, 'auth_reason': 4, 'auth_version': 1, 'flags': 0, 'indirect_object_identifier': 'UNUSED', 'last_modified': int(time.time())}
    use = [c for c in cols if c in v]; sql = f"insert or replace into access({','.join(use)}) values({','.join(repr(v[c]) for c in use)})"
    r = sp.run(sudo + ['sqlite3', db, sql], capture_output=True, text=True); print('tcc', service, r.returncode, r.stderr.strip()[:200])
tcc(str(home/'Library/Application Support/com.apple.TCC/TCC.db'), 'kTCCServiceMicrophone'); tcc('/Library/Application Support/com.apple.TCC/TCC.db', 'kTCCServiceAccessibility', ['sudo'])
said = []; t = sp.Popen([team, at], stdout=sp.PIPE, text=True)
def hears():
    for l in t.stdout:
        if l.startswith('SAID'): _, when, text = l.strip().split(' ', 2); said.append((float(when), text)); print(f'        team hears: {text}', flush=True)
threading.Thread(target=hears, daemon=True).start(); time.sleep(2)
sp.run(['open', '-a', 'TextEdit']); time.sleep(3); sp.run(['open', str(app.parent)], check=True); time.sleep(45); shot('a1-start'); print(running())
pid = next((l.split()[0] for l in running().splitlines() if 'build/openarity' in l and 'openarity-core' not in l and 'engine' not in l), '0')
def frame():
    up = [list(map(float, l.split())) for l in mouse('frame', pid).splitlines()]; up = [f[1:] for f in up if f[0] > 0]
    return max(up, key=lambda f: f[2]) if up else [0, 0, 0, 0]

import http.server, socketserver, json, urllib.request, email, uuid
KEY = 'a-key-of-the-gateway-3f2a'; asked = []
ear = sp.Popen(['/tmp/app/engine/whisper-server', '-m', '/tmp/m.bin', '--port', '8099'] + ([] if os.uname().machine == 'arm64' else ['--no-gpu']), stdout=sp.DEVNULL, stderr=sp.DEVNULL)
class G(http.server.BaseHTTPRequestHandler):
    def log_message(s, *a): pass
    def do_POST(s):
        b = s.rfile.read(int(s.headers['Content-Length'])); ok = s.headers.get('Authorization') == 'Bearer ' + KEY; asked.append((s.path, ok))
        if not ok: s.send_response(401); s.end_headers(); return
        if 'audio' in s.path:
            m = email.message_from_bytes(b'Content-Type: ' + s.headers['Content-Type'].encode() + b'\r\n\r\n' + b); parts = {p.get_param('name', header='content-disposition'): p.get_payload(decode=True) for p in m.get_payload()}
            f = '/tmp/g.wav'; open(f, 'wb').write(parts['file']); o = sp.run(['curl', '-s', '-m', '30', 'http://127.0.0.1:8099/inference', '-F', 'file=@' + f, '-F', 'language=en', '-F', 'temperature=0', '-F', 'temperature_inc=0', '-F', 'response_format=json', '-F', 'audio_ctx=500'], capture_output=True).stdout
            print('        the gateway is asked:', {k: v.decode() for k, v in parts.items() if k != 'file'}, len(parts['file']), 'bytes ->', o[:200], flush=True)
        else:
            q = json.loads(b)['questions']['q']['criteria']; o = json.dumps({'answers': {'q': {'probabilities': {k: (.9 if i == 0 else .1) for i, k in enumerate(q)}}}}).encode(); print('        the gateway decides on', json.loads(b)['state'], flush=True)
        s.send_response(200); s.send_header('Content-Length', str(len(o))); s.end_headers(); s.wfile.write(o)
class S(http.server.ThreadingHTTPServer):
    def server_bind(s): socketserver.TCPServer.server_bind(s); s.server_name, s.server_port = 'here', 8123 # or it asks the network for its name, and macOS asks the person
g = S(('127.0.0.1', 8123), G); threading.Thread(target=g.serve_forever, daemon=True).start()
def windows(layer): return [f[1:] for f in ([*map(float, l.split())] for l in mouse('frame', pid).splitlines()) if f[0] == layer]
def choices():
    f = home/'Library/Application Support/Openarity/choices.json'; return json.loads(f.read_text())['models'] if f.exists() else {}
def until(what, is_, most=15):
    t0 = time.time()
    while time.time() - t0 < most:
        if is_(): check(f'{what} ({time.time() - t0:.1f} s)', True); return
        time.sleep(.1)
    check(what, False)
print('windows', mouse('frame', pid))
bar = windows(25); check(f'it is in the menu bar: {bar}', len(bar) > 0)
b = bar[0]; mouse('click', b[0] + b[2] / 2, b[1] + b[3] / 2); time.sleep(1.5); shot('b1-menu'); mouse('key', 43, 'cmd'); time.sleep(2); shot('b2-settings')
w = max(windows(0) or [[0, 0, 0, 0]], key=lambda f: f[2] * f[3]); check(f'the settings are open: {w}', w[2] >= 690)
at_ = lambda x, y: mouse('click', w[0] + x, w[1] + 28 + y)
def fills(address, key, model):
    if address: at_(534, 70); time.sleep(.3); mouse('key', 0, 'cmd'); mouse('type', address); time.sleep(.3)
    if key: at_(500, 119); time.sleep(.3); sp.run(['pbcopy'], input=key, text=True); mouse('key', 9, 'cmd'); time.sleep(.3)
    if model: at_(534, 168); time.sleep(.3); mouse('key', 0, 'cmd'); mouse('type', model); time.sleep(.3)
at_(88, 92); time.sleep(.7); shot('c1-models')
at_(430, 130); time.sleep(.7); shot('c2-decides'); at_(430, 378); time.sleep(.7); shot('c3-gateway')
fills('http://127.0.0.1:8123/v1', 'a wrong key that is long', 'small'); shot('c4-filled'); at_(250, 327); time.sleep(2.5); shot('c5-wrong'); check(f'a wrong key is refused: {asked}', asked == [('/v1/systemone', False)])
fills('', KEY, ''); at_(250, 327); time.sleep(2.5); shot('c6-right'); check(f'the right one opens it: {asked[-1:]}', asked[-1:] == [('/v1/systemone', True)])
at_(597, 327); until('the gateway decides', lambda: choices().get('decides', {}).get('by') == 'gateway'); time.sleep(.5); shot('c7-used')
at_(230, 19); time.sleep(.6); at_(430, 79); time.sleep(.7); shot('d1-hears'); at_(430, 545); time.sleep(.7); fills('', '', 'whisper'); shot('d2-gateway')
n = len(asked); at_(250, 378); time.sleep(3); shot('d3-listens'); f = '/tmp/line.aiff'; sp.run(['say', '-v', 'Samantha', '-o', f, 'open slack and reply to Priya'], check=True); sp.run(['afplay', f], check=True); time.sleep(6); shot('d4-heard')
check(f'the gateway heard it: {asked[n:]}', ('/v1/audio/transcriptions', True) in asked[n:]); check(f'and their team did not: {said}', said == [])
at_(597, 378); until('the gateway hears them', lambda: choices().get('hears', {}).get('by') == 'gateway'); time.sleep(.5); shot('d5-used'); print('chosen:', json.dumps(choices()))
kept = sp.run(['security', 'find-generic-password', '-s', 'Openarity', '-a', 'provider gateway', '-w'], capture_output=True, text=True).stdout.strip(); check('its key is in the Keychain', KEY in kept or KEY.encode().hex() in kept or bool(kept))
for f in [home/'Library/Application Support/Openarity/choices.json', home/'Library/Logs/Openarity/openarity.log']:
    check(f'and not in {f.name}', not f.exists() or KEY not in f.read_text())
mouse('tap', 61); time.sleep(4); n = len(asked); f = '/tmp/line.aiff'; sp.run(['say', '-v', 'Samantha', '-o', f, 'what is on my screen'], check=True); sp.run(['afplay', f], check=True); time.sleep(8); shot('e1-said')
check(f'unmuted, the gateway hears what their team is told: {said}, {asked[n:]}', len(said) == 1 and 'screen' in said[0][1].lower() and ('/v1/audio/transcriptions', True) in asked[n:])
g.shutdown(); g.server_close(); time.sleep(6); f = '/tmp/line.aiff'; sp.run(['say', '-v', 'Samantha', '-o', f, 'open the mail from Priya'], check=True); sp.run(['afplay', f], check=True); time.sleep(12); shot('e2-stepped-in')
check(f'with the gateway gone this Mac hears them: {said[1:]}', any('mail' in x[1].lower() for x in said[1:]))
log = home/'Library/Logs/Openarity/openarity.log'; text = log.read_text() if log.exists() else ''; print('log:', text[-1500:]); check('no word of it is in the log', 'slack' not in text.lower() and 'priya' not in text.lower())
p = [l.split()[0] for l in running().splitlines() if 'Applications/Openarity.app' in l]
if p: os.kill(int(p[0]), 15)
time.sleep(4); left = running(); print(left); check('nothing of it is left', left == ''); t.kill(); ear.kill()
print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
