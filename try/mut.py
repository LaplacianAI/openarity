"""Break each guard once and see a test fail. mut.run(tree, breakages, only)"""
import subprocess, os, shutil, queue, concurrent.futures as cf, tempfile
S=__import__('os').environ.get('MUT_DIR','/tmp/')
def packages(f):
    p='./'+os.path.dirname(f)+'/'
    return {'./internal/words/':['./internal/words/','./internal/screen/'],'./internal/screen/':['./internal/screen/']}.get(p,[p])
def run(tree, M, only, extra=None):
    todo=[m for m in M if not only or m[0] in only]
    base=tempfile.mkdtemp(prefix='mut',dir=S); trees=queue.Queue(); n=int(os.environ.get('MUT_N','1'))
    for i in range(n):
        d=f'{base}/{i}/apps/device'; shutil.copytree(tree,d); sdk=os.path.join(tree,'../../sdk'); os.path.isdir(sdk) and os.symlink(os.path.realpath(sdk),f'{base}/{i}/sdk'); trees.put(d)
    env={**os.environ,'GOWORK':'off'}
    def one(m):
        name,f,a,b=m; r=trees.get()+'/'
        src=open(r+f).read()
        try:
            if src.count(a)!=1: return name,'NO-OP: found %d'%src.count(a)
            open(r+f,'w').write(src.replace(a,b))
            pk=packages(f)+((extra or {}).get(os.path.dirname(f)) or [])
            t=subprocess.run(['go','test',*pk,'-count=1','-run',os.environ.get('MUT_RUN','.'),'-timeout',os.environ.get('MUT_TIMEOUT','20s')],cwd=r,capture_output=True,text=True,errors='replace',env=env)
            if '[build failed]' in t.stdout or '[setup failed]' in t.stdout: return name,'BUILD: '+' '.join(t.stderr.split())[-160:]
            fails=[l.split()[2] for l in t.stdout.split('\n') if l.startswith('--- FAIL')]
            return name,('caught by '+', '.join(fails[:2]) if fails else ('caught (timeout or panic)' if t.returncode else '*** MISSED'))
        finally:
            open(r+f,'w').write(src); trees.put(r[:-1])
    with cf.ThreadPoolExecutor(n) as ex: res=list(ex.map(one,todo))
    for name,r in res:
        if not r.startswith('caught') or only: print(('  ' if r.startswith('caught') else '! ')+name+': '+r)
    print(len(res),'broken,',sum(r.startswith('caught') for _,r in res),'caught')
    shutil.rmtree(base,ignore_errors=True)
