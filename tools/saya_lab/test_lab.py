import unittest, tempfile
from pathlib import Path
import saya_lab as s

class TestLab(unittest.TestCase):
    def test_quality(self):
        cases=s.suite()
        self.assertEqual(len(cases),13)
        self.assertFalse(s.valid('165',cases[0]))
        self.assertTrue(s.valid('{"ready":true,"count":2}',cases[2]))
        self.assertFalse(s.valid('{"ready":1,"count":2}',cases[2]))
        self.assertFalse(s.valid('{"ready":true,"count":1,"count":2}',cases[2]))

    def test_select(self):
        profiles={'base':3,'fast':1,'wrong':.1}
        ask=lambda v,m:('65' if v>=1 else '0',v,{})
        self.assertEqual(s.optimize(profiles,s.suite()[:1],ask)['recommended'],'fast')
        profiles['fast']=2.99
        self.assertEqual(s.optimize(profiles,s.suite()[:1],ask)['recommended'],'base')
        profiles['base']=.1
        with self.assertRaises(RuntimeError): s.optimize(profiles,s.suite()[:1],ask)

    def test_plan(self):
        node=dict(budget_ram=32,budget_vram=16,load_s={'q':8})
        pool={'local':node,'remote':dict(node,resident='q')}
        j=dict(id='a',queued=0,allowed=list(pool),model='q',vram=16,ram=12)
        self.assertEqual(s.plan(pool,[j],1)['scheduled'][0]['worker'],'remote')
        j['allowed']=['local']
        node['pressure']=True
        self.assertEqual(s.plan(pool,[j],1)['waiting'],['a'])
        node['pressure']=False
        j['vram']=17
        self.assertFalse(s.plan(pool,[j],1)['scheduled'])

    def test_telemetry(self):
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            f=root/'proc/pressure/memory'
            f.parent.mkdir(parents=True)
            f.write_text('some avg10=2.5 avg60=1')
            self.assertEqual(s.telemetry(root)['memory_some'],2.5)

    def test_bench(self):
        with tempfile.TemporaryDirectory() as d:
            f=Path(d)/'fake'
            f.write_text("""#!/bin/sh
echo '[{"avg_ts":42}]'
""")
            f.chmod(0o700)
            out=Path(d)/'report'
            self.assertEqual(s.benchmark('llama',str(f),[],out)['speeds'][0]['tps'],42)
            self.assertTrue(out.exists())
