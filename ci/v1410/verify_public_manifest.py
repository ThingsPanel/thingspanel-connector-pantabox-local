"""Anonymous GHCR index and both child digest verification, no credential output."""
import hashlib, json, urllib.parse, urllib.request

repo = 'thingspanel/thingspanel-connector-pantabox-local'
index_pin = 'sha256:5cf40a7f25d9729cfe53f29393765387832ec51199524f13384de91d6dce9ad9'
expected = {
    'amd64': ('sha256:b4c5f5e681b029a87c3e429bea593f27186b8214ef6914c86dfcac8c1c4fd2ec','sha256:d336bd74d4b63664a202baf159e70f0875d1719beaa25c71e07dc340f4dc92d3'),
    'arm64': ('sha256:2319a679d19357ac4f4a0e889cb9383d8f48503a7cea9e3c7cf573fb6e762072','sha256:2acd6574a8cf3da5d7d0e091fe760962a214d1576e1753d6ffa7c7f9d0482e34'),
}
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self,*args,**kwargs):
        raise ValueError('unexpected registry redirect')
opener=urllib.request.build_opener(NoRedirect)
query=urllib.parse.urlencode({'service':'ghcr.io','scope':'repository:'+repo+':pull'})
with opener.open('https://ghcr.io/token?'+query,timeout=30) as response:
    token=json.load(response)['token']
def manifest(digest):
    request=urllib.request.Request(f'https://ghcr.io/v2/{repo}/manifests/{digest}',headers={
        'Authorization':'Bearer '+token,
        'Accept': 'application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json',
    })
    with opener.open(request,timeout=30) as response: content=response.read()
    assert 'sha256:'+hashlib.sha256(content).hexdigest()==digest
    return json.loads(content)
index=manifest(index_pin)
for arch,(child,config) in expected.items():
    match=[m for m in index['manifests'] if m.get('platform',{}).get('architecture')==arch and m.get('platform',{}).get('os')=='linux']
    assert len(match)==1 and match[0]['digest']==child
    assert manifest(child)['config']['digest']==config
    print('PASS public linux/'+arch+' child manifest and config pin')
