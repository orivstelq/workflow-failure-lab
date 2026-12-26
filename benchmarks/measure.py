"""Compare installed executables on identical local replay and fixture campaigns."""
import argparse
import hashlib
import json
import math
import os
import platform
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

def call(args, expected=(0,)):
    r=subprocess.run(args,stdout=subprocess.PIPE,stderr=subprocess.PIPE,check=False)
    if r.returncode not in expected:raise RuntimeError(f"{args[1]} exited {r.returncode}: {r.stderr[:200]!r}")
    return r.stdout

def summary(xs):
    ys=sorted(xs)
    return {"count":len(ys),"medianMs":round(statistics.median(ys),3),"p95Ms":round(ys[math.ceil(.95*len(ys))-1],3)}

def main():
    a=argparse.ArgumentParser();a.add_argument("baseline",type=Path);a.add_argument("candidate",type=Path);a.add_argument("--samples",type=int,default=30);a.add_argument("--endurance",type=int,default=0);args=a.parse_args()
    bins=[str(x.resolve()) for x in (args.baseline,args.candidate)]
    report={"host":platform.platform(),"versions":[json.loads(call([b,"version"])) for b in bins],"samples":args.samples,"replay":[]}
    with tempfile.TemporaryDirectory(prefix="wflab-measure-") as t:
        d=Path(t);example=json.loads(call([bins[0],"example"]))
        for n in (1,8,24):
            s=dict(example,name=f"Bench {n}",steps=[dict(example["steps"][0],id=f"op{i}",policy="idempotent") for i in range(n)],activeProfile="",profiles=[])
            scenario=d/f"s{n}.json";scenario.write_text(json.dumps(s))
            ws=str(d/"baseline");run=json.loads(call([bins[0],"run","--workspace",ws,str(scenario)]))
            data=call([bins[0],"inspect","--workspace",ws,"--recording",run["id"]]);record=d/f"r{n}.json";record.write_bytes(data);samples=[[],[]]
            for i in range(args.samples+1):
                for j in ([0,1] if i%2==0 else [1,0]):
                    start=time.perf_counter_ns();val=json.loads(call([bins[j],"replay",record]));ms=(time.perf_counter_ns()-start)/1e6
                    if not val["verified"]:raise RuntimeError("recording diverged")
                    if i:samples[j].append(ms)
            report["replay"].append(dict(steps=n,recordingBytes=len(data),baseline=summary(samples[0]),candidate=summary(samples[1]),rawMs=samples))
        scenario=d/"campaign.json";scenario.write_text(json.dumps(example))
        args2=[bins[1],"campaign","--seed","42","--trials","16","--shrink","32",scenario]
        results=[];deadline=time.monotonic()+args.endurance;digest=None
        start=time.monotonic();total=0
        while len(results)<args.samples or time.monotonic()<deadline:
            t0=time.perf_counter_ns();raw=call(args2,(5,));res=json.loads(raw);results.append((time.perf_counter_ns()-t0)/1e6)
            h=hashlib.sha256(raw).hexdigest()
            if res["finding"]["receiptSeqs"]!=[1,2] or (digest and digest!=h):raise RuntimeError("campaign drifted")
            total+=res["trialsRun"]+res["shrinkRuns"]+res["verificationRuns"];digest=h
        report["campaign"]={**summary(results),"wallSeconds":round(time.monotonic()-start,3),"fixtureExecutions":total,"reportSHA256":digest}
    print(json.dumps(report,indent=2))
if __name__=="__main__":main()
