"""The app as it lies on a person's Mac: a starter that macOS knows, the window, the core and the ear. A tap on the right option key and a click on the microphone have it hear what this Mac says, and mute it."""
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
print('the bubble lies at', frame()); plain = lambda s: re.sub(r'[^a-z0-9 ]', '', s.lower()).strip()
def says(line):
    f = '/tmp/line.aiff'; sp.run(['say', '-v', 'Samantha', '-o', f, line], check=True); n = len(said); sp.run(['afplay', f], check=True); ended = time.time()
    while time.time() - ended < 15 and len(said) == n: time.sleep(.01)
    time.sleep(1); return ' '.join(plain(x[1]) for x in said[n:])
mouse('tap', 61); time.sleep(4); shot('a2-hears'); print('the bubble lies at', frame())
got = says('what is on my screen'); check(f'a tap on the right option key, and it hears: {got}', got == 'what is on my screen'); shot('a3-said')
time.sleep(12); f = frame(); print('the bubble lies at', f); mouse('click', f[0] + f[2] - 21, f[1] + 21); time.sleep(1.5); shot('a4-clicked')
got = says('this is for nobody at all'); check(f'a click on the microphone mutes it: {got!r}', got == '')
f = frame(); mouse('click', f[0] + f[2] - 21, f[1] + 21); time.sleep(3); got = says('open the mail from Priya'); check(f'and the next one has it hear: {got}', got == 'open the mail from priya'); shot('a5-again')
mouse('tap', 61); time.sleep(1.5); got = says('this is for nobody either'); check(f'and a tap mutes it: {got!r}', got == '')
log = home/'Library/Logs/Openarity/openarity.log'; text = log.read_text() if log.exists() else ''; print('log:', text[-1200:]); check('no word of it is in the log', 'screen' not in text.lower() and 'priya' not in text.lower())
p = [l.split()[0] for l in running().splitlines() if 'Applications/Openarity.app' in l]
if p: os.kill(int(p[0]), 15)
time.sleep(4); left = running(); print(left); check('nothing of it is left', left == ''); t.kill()
print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
