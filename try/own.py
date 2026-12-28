"""They get a model from Hugging Face, try it with a voice, use it, and take it away again."""
import json, os, re, subprocess as sp, sys, threading, time
core, team = sys.argv[1:3]; at = '127.0.0.1:21999'; bad = []
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what, flush=True); ok or bad.append(what)
said = []; t = sp.Popen([team, at], stdout=sp.PIPE, text=True)
def hears():
    for l in t.stdout:
        if l.startswith('SAID'): said.append(l.strip().split(' ', 2)[2]); print('        team hears:', said[-1], flush=True)
threading.Thread(target=hears, daemon=True).start(); time.sleep(2)
p = sp.Popen([core, 'run'], stdin=sp.PIPE, stdout=sp.PIPE, text=True); now = {}
def shows():
    for l in p.stdout: now.clear(); now.update(json.loads(l))
threading.Thread(target=shows, daemon=True).start()
def does(**d): p.stdin.write(json.dumps(d) + '\n'); p.stdin.flush()
def until(what, is_, most=60):
    began = time.time()
    while time.time() - began < most:
        try:
            if is_(): check(f'{what} ({time.time()-began:.1f} s)', True); return True
        except (KeyError, TypeError, AttributeError, IndexError, StopIteration, RuntimeError): pass
        time.sleep(.02)
    check(f'{what}: never. {json.dumps({k: now.get(k) for k in ("voice", "talk", "models")})[:1500]}', False); return False
person = lambda line: sp.Popen(['say', '-v', 'Daniel', '-a', 'BlackHole 2ch', line])
engines = lambda: sorted(set(re.findall(r'-m (\S.*?\.(?:bin|gguf))', sp.run(['ps', '-axo', 'command'], capture_output=True, text=True).stdout.replace('Application Support', 'Application_Support'))))
names = lambda: [e.rsplit('/', 1)[-1] for e in engines()]
B = 'ggerganov/whisper.cpp/ggml-base.bin'; F = {'for': 'hears'}
mine = lambda: next(w for w in now['models']['hears']['who'] if w.get('of') == B)
until('it is linked', lambda: now['linked']['person'] == 'Dana'); until('its ear is there', lambda: 'voice' in now and not now['voice'].get('comes'), 600)
print('   run:', names())
does(do='look', text='https://huggingface.co/ggerganov/whisper.cpp/blob/main/ggml-base.bin', **F); until('it runs here', lambda: now['models']['look']['of'] == B); print('  ', {k: v for k, v in now['models']['look'].items() if k != 'files'})
does(do='get', text=B, **F); until('it is here', lambda: not mine().get('gets') and not mine().get('comes'), 300)
does(do='try', text=B, by='here', yes=True, **F); until('it listens', lambda: now['models']['try']['went'] == 'listens', 120); print('   run:', names()); check('beside the one that does the job', len([n for n in names() if 'ggml' in n]) == 2)
time.sleep(1); person('reply to Priya that Friday works').wait(); until('it heard them', lambda: now['models']['try']['went'] in ('well', 'late'), 30); print('  ', now['models'].get('try')); check('and heard them right', 'friday works' in now['models']['try'].get('title', '').lower())
time.sleep(2); print('   run:', names()); check('its engine is over with the try', [n for n in names() if 'ggml' in n] == ['49c8fb02b65e-ggml-small-q8_0.bin']); check('and the team was told nothing', not said)
does(do='pick', text=B, by='here', **F); until('it hears them from now on', lambda: now['models']['hears'].get('model') == B); time.sleep(6); print('   run:', names()); check('it alone', len([n for n in names() if 'ggml' in n]) == 1 and 'base' in ' '.join(names()))
does(do='hear', yes=True); until('it hears them', lambda: now['voice']['on'], 40); time.sleep(1); person('what is new').wait(); until('the team hears it', lambda: said and 'new' in said[-1].lower(), 30)
does(do='hear', yes=False); does(do='drop', text=B, **F); until('it is gone', lambda: not any(w.get('of') == B for w in now['models']['hears']['who'])); time.sleep(5); print('   run:', names()); check('the one of this app hears them again', [n for n in names() if 'ggml' in n] == ['49c8fb02b65e-ggml-small-q8_0.bin'])
print('   on the disk:', sorted(os.listdir(os.path.expanduser('~/Library/Application Support/Openarity/models'))))
does(do='try', by='here', yes=True, **F); until('the one of this app is tried too', lambda: now['models']['try']['went'] == 'listens', 30); does(do='try')
p.stdin.close(); p.wait(20); t.kill(); time.sleep(1); check('nothing runs after it', not names()); print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)
