#!/usr/bin/env python3
from lab_api import *
from hashlib import sha256
admin,tenant=init()
catalog=api('GET','/api/v1/plugin/catalog',admin)
installation=next(e['installation'] for e in catalog if e['id']=='pantabox-local')
if installation['state']!='enabled':raise RuntimeError('Plugin is not enabled; do not create bindings')
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'pantabox-local'})
plugin_id=plugin.get('id') if isinstance(plugin,dict) else None
assert plugin_id
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':plugin_id})
assert 'device_key' in json.dumps(form) and 'read_max_current' in json.dumps(form)
print('Platform service plugin registry & voucher form OK')
statefile='p037-bound-ids.json'
state={}
def persist(task,values):
    state.setdefault(task,{}).update(values);save_private(statefile,state)
tasks=[
 ('PANTAA','TP819-P037-A',{'endpoint':'http://172.31.219.240:8080','device_key':'TP819-P037-A','interval_seconds':10,'read_max_current':True},
  {'cp_state_code':2,'enabled_raw':1,'active_power_w':-125.5,'configured_max_current_a':16}),
 ('PANTAB','TP819-P037-B',{'endpoint':'http://172.31.219.240:8081','device_key':'TP819-P037-B','interval_seconds':10},
  {'cp_state_code':0,'enabled_raw':0,'active_power_w':0})
]
for task,uid,config,expected in tasks:
    voucher=json.dumps(config,separators=(',',':'))
    persist(task,{'voucher':voucher})
    a=api('POST','/api/v1/service/access',tenant,{'name':'TP819-LAB-'+task,'service_plugin_id':plugin_id,'voucher':voucher},headers={'Idempotency-Key':'tp819-lab-p037-'+task+'-access'})
    persist(task,{'access_id':a['id']})
    discovered=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})
    records=discovered.get('list',[]) if isinstance(discovered,dict) else []
    assert len(records)==1
    device=records[0]
    expected_id='panta-'+sha256(('pantabox:'+config['endpoint']+'\x00'+uid).encode()).hexdigest()[:32]
    ident=json.loads(device['protocol_config'])
    assert expected_id==device.get('device_number')==ident.get('remote_id')==ident.get('device_number')
    name='TP819-LAB-'+task+'-read-only-model'
    t=api('POST','/api/v1/device/template',tenant,{'name':name,'description':'Read-only synthetic lab fixture; no actual equipment'})
    if isinstance(t,dict) and t.get('id'):tid=t['id']
    else:
        items=api('GET','/api/v1/device/template',tenant,query={'name':name,'page':1,'page_size':10})
        hits=[x for x in items['list'] if x.get('name')==name]
        assert len(hits)==1;tid=hits[0]['id']
    persist(task,{'template_id':tid})
    for key in expected:
        unit='W' if key.endswith('_w') else 'kWh' if key.endswith('_kwh') else 'A' if key.endswith('_a') else 'V' if key.endswith('_v') else '%' if key.endswith('_pct') else ''
        api('POST','/api/v1/device/model/telemetry',tenant,{'data_identifier':key,'data_name':key,'unit':unit,'data_type':'Number','read_write_flag':'R','description':'Read-only synthetic fixture value','device_template_id':tid})
    new=api('POST','/api/v1/device_config',tenant,{'name':'TP819-LAB-'+task+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid})
    assert new.get('id');persist(task,{'config_id':new['id']})
    result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':a['id'],'device_list':[{'device_name':'TP819-LAB-'+task,'device_number':device['device_number'],'device_config_id':new['id'],'protocol_config':device['protocol_config']}]})
    if isinstance(result,list) and len(result)==1:d=result[0]
    else:
        rows=api('GET','/api/v1/device/list',tenant,query={'name':'TP819-LAB-'+task,'page':1,'page_size':10})
        hits=[r for r in rows['list'] if r.get('name')=='TP819-LAB-'+task];assert len(hits)==1;d=hits[0]
    assert d.get('id')
    persist(task,{'device_id':d['id'],'device_number':expected_id,'expected':expected})
assert len({x['device_id'] for x in state.values()})==2
print('BIND COMPLETE')
