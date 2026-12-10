# SPDX-License-Identifier: GPL-3.0-only
"""Optional integration against an operator-supplied ZeroTier binary; uses only temp data."""
import argparse, tempfile, pathlib, json, subprocess, socket, time
import urllib.request, urllib.error, http.cookiejar, secrets

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--zerotier', required=True, help='Path to an existing zerotier-one executable')
parser.add_argument('--panel', default='./dist/ztnet-go', help='Path to the built ZTNET Go executable')
args = parser.parse_args()
ZT = str(pathlib.Path(args.zerotier).resolve())
PANEL = str(pathlib.Path(args.panel).resolve())

def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]

def stop(p):
    if p and p.poll() is None:
        p.terminate()
        try:
            p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()

with tempfile.TemporaryDirectory(prefix='ztnet-live-api-') as td:
    root = pathlib.Path(td)
    home = root / 'zerotier'
    home.mkdir()
    ztport, panelport = free_port(), free_port()
    (home / 'local.conf').write_text(json.dumps({'settings': {
        'primaryPort': ztport, 'portMappingEnabled': False, 'secondaryPort': 0, 'tertiaryPort': 0
    }}))
    zlog, plog = open(root / 'zt.log', 'w+'), open(root / 'panel.log', 'w+')
    zp = pp = None
    try:
        zp = subprocess.Popen([ZT, '-U', '-p' + str(ztport), str(home)], stdout=zlog, stderr=zlog)
        for _ in range(100):
            if zp.poll() is not None:
                raise RuntimeError('ZeroTier exited')
            try:
                token = (home / 'authtoken.secret').read_text().strip()
                req = urllib.request.Request(f'http://127.0.0.1:{ztport}/status', headers={'X-ZT1-Auth': token})
                zstatus = json.load(urllib.request.urlopen(req, timeout=1))
                break
            except (OSError, urllib.error.URLError):
                time.sleep(.1)
        else:
            raise RuntimeError('ZeroTier API not ready')
        cfg = root / 'config.json'
        cfg.write_text(json.dumps({
            'http': {'listen': f'127.0.0.1:{panelport}', 'public_url': f'http://127.0.0.1:{panelport}'},
            'database': {'path': str(root / 'panel.db')},
            'zerotier': {'url': f'http://127.0.0.1:{ztport}', 'token_file': str(home / 'authtoken.secret'), 'timeout_seconds': 5}
        }))
        password = secrets.token_urlsafe(24)
        subprocess.run([PANEL, 'admin', 'create', '--config', str(cfg), '--username', 'admin', '--password-stdin'],
                       input=password + '\n', text=True, check=True, capture_output=True)
        pp = subprocess.Popen([PANEL, 'serve', '--config', str(cfg)], stdout=plog, stderr=plog)
        base = f'http://127.0.0.1:{panelport}'
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        csrf = ''

        def call(method, path, data=None):
            headers = {'Content-Type': 'application/json', 'Origin': base}
            if csrf:
                headers['X-CSRF-Token'] = csrf
            req = urllib.request.Request(base + '/api' + path,
                data=json.dumps(data).encode() if data is not None else None, method=method, headers=headers)
            try:
                with opener.open(req, timeout=10) as response:
                    return json.load(response)
            except urllib.error.HTTPError as e:
                raise RuntimeError(f'{method} {path}: HTTP {e.code} {e.read().decode()}')

        for _ in range(50):
            try:
                call('GET', '/health')
                break
            except Exception:
                time.sleep(.1)
        auth = call('POST', '/auth/login', {'username': 'admin', 'password': password})
        csrf = auth['csrfToken']
        from urllib.parse import urlencode
        def rpc(name, values=None, mutation=False):
            envelope={'0':{'json':values or {}}}
            if mutation:
                result=call('POST', '/trpc/'+name+'?batch=1', envelope)[0]
            else:
                result=call('GET', '/trpc/'+name+'?'+urlencode({'batch':'1','input':json.dumps(envelope)}))[0]
            if 'error' in result:
                raise RuntimeError(name+': '+json.dumps(result['error']))
            return result['result']['data']['json']
        # Exercise the actual protocol used by the imported upstream browser.
        assert rpc('auth.me')['username']=='admin'
        network=rpc('network.createNetwork',{},True)
        nwid=network['id']
        updated=rpc('network.networkName',{'nwid':nwid,'updateParams':{'name':'upstream-ui-live'}},True)
        assert updated['id']==nwid and updated['name']=='upstream-ui-live'
        rpc('network.easyIpAssignment',{'nwid':nwid,'updateParams':{'routes':[{'target':'10.233.0.0/24','via':None}]}},True)
        rpc('network.advancedIpAssignment',{'nwid':nwid,'updateParams':{'ipAssignmentPools':[{'ipRangeStart':'10.233.0.10','ipRangeEnd':'10.233.0.200'}]}},True)
        rpc('network.setFlowRule',{'nwid':nwid,'updateParams':{'flowRoute':'accept;'}},True)
        member=rpc('networkMember.create',{'nwid':nwid,'id':'abcdef0123'},True)
        assert member['authorized'] is False
        member=rpc('networkMember.Update',{'nwid':nwid,'memberId':'abcdef0123','updateParams':{'authorized':True,'name':'Live member','ipAssignments':['10.233.0.11']}},True)
        members=rpc('network.getNetworkMembers',{'nwid':nwid,'page':0,'pageSize':10})
        assert members['totalCount']==1 and members['members'][0]['authorized'] is True, members
        rpc('networkMember.updateMemberNotes',{'nwid':nwid,'memberId':'abcdef0123','notes':'persistent original UI notes'},True)
        rpc('networkMember.stash',{'nwid':nwid,'id':'abcdef0123'},True)
        rpc('networkMember.delete',{'nwid':nwid,'id':'abcdef0123'},True)
        restored=rpc('networkMember.create',{'nwid':nwid,'id':'abcdef0123'},True)
        assert restored['deleted'] is False and restored['permanentlyDeleted'] is False
        assert rpc('networkMember.getMemberNotes',{'nwid':nwid,'memberId':'abcdef0123'})['notes']=='persistent original UI notes'
        rpc('org.createOrg',{'orgName':'Live organization'},True)
        org=rpc('org.getAllOrg')[0]
        org_id=org['id']
        rpc('org.createOrgNetwork',{'organizationId':org_id,'networkName':'Organization network'},True)
        rpc('org.sendMessage',{'organizationId':org_id,'message':'original chat protocol'},True)
        assert rpc('org.getMessages',{'organizationId':org_id})[0]['content']=='original chat protocol'
        token=rpc('auth.addApiToken',{'name':'live token','daysToExpire':'never','apiAuthorizationType':['PERSONAL']},True)['token']
        req=urllib.request.Request(base+'/api/v1/network',headers={'x-ztnet-auth':token})
        with urllib.request.urlopen(req,timeout=10) as response:
            personal=json.load(response)
        assert any(n.get('nwid',n.get('id'))==nwid for n in personal), personal
        # Native Planet generation and private-key export in an isolated home.
        identity=(home/'identity.public').read_text().strip()
        planet=rpc('admin.makeWorld',{'plRecommend':True,'rootNodes':[{'identity':identity,'endpoints':['203.0.113.11/'+str(ztport)]}]},True)
        assert planet['restartRequired'] is True and (home/'planet').read_bytes()[0]==1
        with opener.open(base+'/api/planet',timeout=10) as response:
            assert response.read()==(home/'planet').read_bytes()
        with opener.open(base+'/api/mkworld/config',timeout=10) as response:
            assert response.read()[:2]==b'PK'
        rpc('admin.resetWorld',{},True)
        backup=rpc('admin.createBackup',{'includeDatabase':True,'includeZerotier':False,'backupName':'live-snapshot'},True)
        rpc('admin.updateGlobalOptions',{'siteName':'changed after snapshot'},True)
        restore=rpc('admin.restoreBackup',{'fileName':backup['fileName'],'restoreDatabase':True,'restoreZerotier':False},True)
        assert restore['restoredDatabase'] is True
        assert call('GET','/auth/session')['authenticated'] is False
        auth=call('POST','/auth/login',{'username':'admin','password':password});csrf=auth['csrfToken']
        assert rpc('admin.getAllOptions')['siteName']=='ZTNET Go'
        rpc('org.deleteOrg',{'organizationId':org_id},True)
        rpc('network.deleteNetwork',{'nwid':nwid},True)
        assert rpc('network.getUserNetworks')==[]
        call('POST', '/auth/logout', {})
        assert call('GET', '/auth/session')['authenticated'] is False
        print(json.dumps({'result': 'PASS', 'zerotierVersion': zstatus.get('version'), 'scenarios': [
            'upstream tRPC batch/SuperJSON login', 'real controller network CRUD', 'IP pools/routes',
            'flow rules', 'member authorize/stash/delete/restore', 'member notes', 'organizations and chat',
            'scoped REST token', 'native Planet generation/download/export/reset', 'SQLite backup/restore/session invalidation', 'logout'
        ]}, ensure_ascii=False))
    except Exception:
        for name, log in [('zerotier', zlog), ('panel', plog)]:
            log.flush()
            log.seek(0)
            print(name + ' log:', log.read()[-3000:])
        raise
    finally:
        stop(pp)
        stop(zp)
        zlog.close()
        plog.close()
