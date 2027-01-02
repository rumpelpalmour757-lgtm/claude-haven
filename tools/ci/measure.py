import sys,time,pathlib,statistics as st
sys.path.insert(0,str(pathlib.Path(__file__).resolve().parents[2]))
import taipei_time
def t(name,fn,n=10):
    w=[];c=[]
    for _ in range(n):
        if sys.platform=='darwin':
            import resource as r; u=lambda:sum(sum(r.getrusage(k)[:2]) for k in(r.RUSAGE_SELF,r.RUSAGE_CHILDREN))
        else: u=time.process_time
        a=time.perf_counter();b=u()
        try: fn()
        except Exception as e: err=type(e).__name__
        w.append(time.perf_counter()-a);c.append(u()-b)
    print(f'{name}: wall median {st.median(w)*1000:.1f} ms, cpu median {st.median(c)*1000:.1f} ms, n={n}',flush=True)
if sys.platform=='win32':
    import windows_haven as h, machine_inventory as mi, exit_check, subprocess, queue, threading, v2rayn_watch as vw
    from haven_session import fixed_taipei
    t('guard: network_token',h.network_token); t('guard: fixed_taipei',fixed_taipei); t('guard: verify (no account)',h.verify)
    t('inventory full read',mi.inspect_machine,5); t('exit_check.path',lambda:exit_check.path('1.1.1.1'))
    q=queue.Queue();stop=threading.Event();th=threading.Thread(target=vw.start_worker,args=(vw.FAST,'fast',q,stop,1),daemon=True);th.start()
    a=time.time();k=0
    while time.time()-a<30:
        try:
            if q.get(timeout=1)[1]: k+=1
        except queue.Empty: pass
    out=subprocess.run(['powershell','-NoProfile','-c',"Get-CimInstance Win32_Process -Filter \"ParentProcessId=%d\" | %%{ '{0} {1} ms cpu' -f $_.Name, (($_.KernelModeTime+$_.UserModeTime)/10000) }"%__import__('os').getpid()],capture_output=True,text=True).stdout
    print('recorder 1s interval, samples in 30 s:',k,out); stop.set()
else:
    import macos_haven as h
    from haven_session import fixed_taipei
    PF=h.PF
    def rules():
        h._run('/usr/bin/dscl','.','-list','/Users','UniqueID'); h._run('/usr/bin/id','-G','root')
        for a in((PF,'-s','info'),(PF,'-s','rules'),(PF,'-a','com.apple','-s','rules')): h._run(*a)
        h._run(PF,'-nv','-f','-',data=b'pass out quick on lo0\n')
    t('network_token (2 processes)',h.network_token); t('fixed_taipei (3)',fixed_taipei); t('rule verify equivalent (6)',rules)
    t('whole guard round (11)',lambda:(h.network_token(),rules(),fixed_taipei()))
