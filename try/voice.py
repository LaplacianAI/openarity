"""The core with a real microphone, which hears what this Mac says itself: BlackHole is both its speaker and its microphone."""
import json, os, pathlib, re, subprocess as sp, sys, threading, time
core, team = sys.argv[1:3]; at = '127.0.0.1:21999'; bad = []
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what, flush=True); ok or bad.append(what)
said = []; t = sp.Popen([team, at], stdout=sp.PIPE, text=True)
def hears():
    for l in t.stdout:
        if l.startswith('SAID'): _, when, text = l.strip().split(' ', 2); said.append((float(when), text)); print(f'        team hears: {text}', flush=True)
        else: print('        team:', l.strip(), flush=True)
threading.Thread(target=hears, daemon=True).start(); time.sleep(2)
p = sp.Popen([core, 'run'], stdin=sp.PIPE, stdout=sp.PIPE, text=True); now = {}; words = []
def shows():
    for l in p.stdout:
        now.clear(); now.update(json.loads(l)); v = now.get('voice') or {}
        if v.get('words') and (not words or words[-1][1] != v['words']): words.append((time.time(), v['words']))
threading.Thread(target=shows, daemon=True).start()
def does(**d): p.stdin.write(json.dumps(d) + '\n'); p.stdin.flush()
def until(what, is_, most=60):
    began = time.time()
    while time.time() - began < most:
        try:
            if is_(): check(f'{what} ({time.time()-began:.1f} s)', True); return True
        except (KeyError, TypeError, AttributeError): pass
        time.sleep(.02)
    check(f'{what}: never. It shows {json.dumps(now)[:700]}', False); return False
voice = lambda: now.get('voice') or {}
until('it is linked', lambda: now['linked']['person'] == 'Dana')
until('its ear is there', lambda: 'voice' in now and not voice().get('comes'), 600); time.sleep(50)
does(do='hear', yes=True)
if not until('it hears them', lambda: voice()['on'], 30): print(json.dumps(now, indent=1)); sys.exit(1)
time.sleep(1.5); print('capture:', sp.run("ioreg -l -w0 | grep -c 'IOAudioEngineState' ; pmset -g assertions | grep -i audio | head -3", shell=True, capture_output=True, text=True).stdout.strip())
plain = lambda s: re.sub(r'[^a-z0-9 ]', '', s.lower()).strip()
def says(line, voice_='Samantha'):
    f = '/tmp/line.aiff'; sp.run(['say', '-v', voice_, '-o', f, line], check=True)
    n, m = len(said), len(words); began = time.time(); sp.run(['afplay', f], check=True); ended = time.time()
    while time.time() - ended < 15 and len(said) == n: time.sleep(.01)
    time.sleep(1.5); got = [x[1] for x in said[n:]]; first = words[m][0] - began if len(words) > m else -1
    whole = ' '.join(plain(g) for g in got)
    if not got: print('    it shows', json.dumps({k: now.get(k) for k in ('voice', 'talk')})[:600], flush=True)
    print(f'  “{line}” -> {got}; first words after {first:.2f} s; there {said[n][0]-ended if len(said) > n else -1:.2f} s after its end', flush=True); return whole
ok = 0
for l in ('what is on my screen', 'reply to Priya that Friday works', 'open the second one and read it to me', 'show me my calendar'): ok += says(l) == plain(l)
check(f'{ok} of 4 are heard word for word', ok >= 3)
sp.run(['SwitchAudioSource', '-t', 'input', '-s', os.environ.get('OTHER', '')]); time.sleep(1.5); sp.run(['SwitchAudioSource', '-t', 'input', '-s', 'BlackHole 2ch']); time.sleep(1.5)
check('it hears them after another microphone was chosen, and this one again', voice()['on'] and says('open the mail from Priya') != '')
does(do='hear', yes=False); until('it is muted', lambda: not voice()['on'], 5); n = len(said)
sp.run(['say', '-v', 'Samantha', 'this is for nobody at all']); time.sleep(3); check('muted it hears nothing', len(said) == n)
does(do='hear', yes=True); until('it hears them again', lambda: voice()['on'], 10); time.sleep(1); check('and what they say', says('what is new') != '')
does(do='hear', yes=False); p.stdin.close(); p.wait(20); check('it ends', p.returncode == 0)
time.sleep(1); left = sp.run('pgrep -fl whisper-server', shell=True, capture_output=True, text=True).stdout.strip(); check('no engine is left ' + left, not left)
t.kill(); print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
