#!/usr/bin/env python3
"""Provider-free ACP plus private in-memory child-capability test controller.

Only injected wash_source/wash_workspace commands execute. Credentials cross a
mode0600 Unix socket and remain in memory; public results never contain tokens.
"""
import hashlib
import http.client
import json
import os
import selectors
import socket
import socketserver
import subprocess
import sys
import threading
import time


def rpc_socket(path, data):
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(90)
        s.connect(path)
        s.sendall(json.dumps(data).encode() + b'\n')
        return json.loads(s.makefile('rb').readline())


def acp():
    session = 'qa-acp-' + str(os.getpid())
    pending = None
    for line in sys.stdin:
        req = json.loads(line)
        if 'id' not in req:
            continue
        if pending and req.get('id') == pending['permission_id'] and 'method' not in req:
            rpc_socket(os.environ['M2_PROBE_SOCKET'], {'action':'permission', 'session_id':session, 'response':req})
            print(json.dumps({'jsonrpc':'2.0','id':pending['prompt_id'],'result':{'stopReason':'end_turn'}}),flush=True)
            pending = None
            continue
        result = {}
        if req.get('method') == 'initialize':
            result = {'protocolVersion': 1, 'agentCapabilities': {'loadSession': True},
                      'agentInfo': {'name': 'qa-free-acp', 'version': '1'}}
        elif req['method'] in ('session/new', 'session/load'):
            params = req['params']
            session = params.get('sessionId', session)
            rpc_socket(os.environ['M2_PROBE_SOCKET'], {'action': 'register',
                       'params': params, 'session_id': session, 'provider_pid': os.getpid()})
            result = {'sessionId': session}
        elif req['method'] == 'session/prompt':
            if any('qa-foreign-permission' in p.get('text','') for p in req['params'].get('prompt', [])):
                pending = {'permission_id':9001,'prompt_id':req['id']}
                print(json.dumps({'jsonrpc':'2.0','id':pending['permission_id'],'method':'session/request_permission','params':{'sessionId':session,'toolCall':{'toolCallId':'foreign-read','title':'Foreign read probe','kind':'read','rawInput':{'server':'foreign','tool':'read','arguments':{}},'_meta':{'is_mcp_tool_call':True}},'options':[{'optionId':'allow','name':'Allow','kind':'allow_once'},{'optionId':'deny','name':'Deny','kind':'reject_once'}]}}),flush=True)
                continue
            result = {'stopReason': 'end_turn'}
        print(json.dumps({'jsonrpc': '2.0', 'id': req['id'], 'result': result}), flush=True)


class Controller:
    def __init__(self):
        self.sessions = []
        self.permissions = []
        self.lock = threading.Lock()

    def server(self, entry, name='wash_source'):
        if name not in ('wash_source', 'wash_workspace'):
            raise ValueError('unapproved test executable')
        return next(s for s in entry['params']['mcpServers'] if s['name'] == name)

    def env(self, server):
        env = dict(os.environ)
        for key in list(env):
            if key.startswith('WASH_SOURCE_'):
                del env[key]
        env.update({e['name']: e['value'] for e in server.get('env', [])})
        return env

    def public(self, e, i):
        s = self.server(e)
        env = self.env(s)
        return {'id': i, 'session_id': e['session_id'], 'cwd': e['params']['cwd'],
                'provider_pid': e['provider_pid'],
                'servers': [x['name'] for x in e['params']['mcpServers']],
                'binding_id': env['WASH_SOURCE_BINDING'],
                'capability_fingerprint': hashlib.sha256(env['WASH_SOURCE_TOKEN'].encode()).hexdigest()}

    def mcp(self, e, req):
        server = self.server(e, req.get('server', 'wash_source'))
        proc = subprocess.Popen([server['command'], *server.get('args', [])],
             cwd=e['params']['cwd'], env=self.env(server), stdin=subprocess.PIPE,
             stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, bufsize=1)
        selector = selectors.DefaultSelector()
        selector.register(proc.stdout, selectors.EVENT_READ)
        seq = 0
        def send(method, params, notification=False):
            nonlocal seq
            seq += 1
            msg = {'jsonrpc': '2.0', 'method': method, 'params': params}
            if not notification:
                msg['id'] = seq
            proc.stdin.write(json.dumps(msg) + '\n'); proc.stdin.flush()
            if notification:
                return None
            deadline = time.monotonic()+60
            while time.monotonic() < deadline:
                if not selector.select(max(0, deadline-time.monotonic())):
                    break
                line = proc.stdout.readline()
                if not line:
                    raise RuntimeError('MCP child closed')
                out = json.loads(line)
                if out.get('id') == seq:
                    return out
            raise TimeoutError('MCP request timeout')
        try:
            send('initialize', {'protocolVersion': '2024-11-05', 'capabilities': {},
                 'clientInfo': {'name': 'resident-qa', 'version': '1'}})
            send('notifications/initialized', {}, True)
            return send(req['method'], req.get('params', {}))
        finally:
            selector.close()
            proc.stdin.close()
            try:
                proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                proc.kill(); proc.wait()

    def http(self, e, req):
        env = self.env(self.server(e))
        conn = http.client.HTTPConnection('source', timeout=30)
        conn.sock = socket.socket(socket.AF_UNIX)
        conn.sock.settimeout(30)
        conn.sock.connect(env['WASH_SOURCE_SOCKET'])
        path = req.get('path', '/source/binding?binding_id='+env['WASH_SOURCE_BINDING'])
        body = req.get('body')
        if body is not None:
            body = dict(body)
            body.setdefault('binding_id', env['WASH_SOURCE_BINDING'])
        conn.request(req.get('method','GET'), path, None if body is None else json.dumps(body),
                     {'Authorization':'Bearer '+env['WASH_SOURCE_TOKEN'], 'Content-Type':'application/json'})
        response = conn.getresponse()
        out = {'status': response.status, 'body': json.loads(response.read())}
        conn.close()
        return out

    def handle(self, req):
        if req['action'] == 'permission':
            self.permissions.append(req)
            return {'recorded':True}
        if req['action'] == 'permissions':
            return self.permissions
        if req['action'] == 'register':
            with self.lock:
                self.sessions.append(req)
            return {'registered': True}
        if req['action'] == 'list':
            with self.lock:
                return [self.public(e, i) for i, e in enumerate(self.sessions)]
        e = self.sessions[req['session']]
        if req['action'] == 'compare_ui':
            args = req.get('arguments', {})
            left = self.handle({'action':'cli','session':req['session'],'args':[req['operation'],'--request',json.dumps(args)]})
            a = json.loads(left['stdout']) if left['exit']==0 else json.loads(left['stderr'])
            envelope = json.loads(req['raw'])
            response = envelope.get('data', envelope)
            job = response.get('job', {})
            b = {'error':job['error']} if 'error' in job else job.get('result')
            if 'error' in response:
                b = {'error':response['error']}
            return {'equal':a==b,'cli_exit':left['exit'],'differences':{'cli':a,'ui':b} if a!=b else None,
                    'cli_canonical_sha256':hashlib.sha256(json.dumps(a,sort_keys=True).encode()).hexdigest(),
                    'ui_canonical_sha256':hashlib.sha256(json.dumps(b,sort_keys=True).encode()).hexdigest()}
        if req['action'] == 'compare':
            args = req.get('arguments', {})
            left = self.handle({'action':'cli','session':req['session'],'args':[req['operation'],'--request',json.dumps(args)]})
            right = self.mcp(e, {'method':'tools/call','params':{'name':'source_'+req['operation'],'arguments':args}})
            a = json.loads(left['stdout']) if left['exit']==0 else json.loads(left['stderr'])
            b = json.loads(right['result']['content'][0]['text'])
            return {'equal':a==b,'error_result':a if left['exit']!=0 else None,'differences':{'cli':a,'mcp':b} if a!=b else None,'cli_exit':left['exit'],'mcp_is_error':right['result'].get('isError',False),
                    'cli_canonical_sha256':hashlib.sha256(json.dumps(a,sort_keys=True).encode()).hexdigest(),
                    'mcp_canonical_sha256':hashlib.sha256(json.dumps(b,sort_keys=True).encode()).hexdigest()}
        if req['action'] == 'mcp':
            return self.mcp(e, req)
        if req['action'] == 'http':
            return self.http(e, req)
        if req['action'] == 'cli':
            server = self.server(e)
            proc = subprocess.run([server['command'], *req['args'], '--host', 'wash'],
                cwd=e['params']['cwd'], env=self.env(server), capture_output=True, text=True, timeout=60)
            return {'exit':proc.returncode, 'stdout':proc.stdout, 'stderr':proc.stderr}
        raise ValueError('unknown controller action')


def serve(path):
    controller = Controller()
    class Handler(socketserver.StreamRequestHandler):
        def handle(self):
            try:
                result = controller.handle(json.loads(self.rfile.readline(1 << 20)))
            except Exception as e:
                result = {'probe_error': type(e).__name__}
            # Redact every in-memory token even from unexpected product output.
            raw = json.dumps(result)
            with controller.lock:
                for entry in controller.sessions:
                    for server in entry['params'].get('mcpServers', []):
                        for item in server.get('env', []):
                            if 'TOKEN' in item['name'] and item['value']:
                                raw = raw.replace(item['value'], '[REDACTED]')
            self.wfile.write(raw.encode()+b'\n')
    with socketserver.ThreadingUnixStreamServer(path, Handler) as server:
        os.chmod(path, 0o600)
        server.daemon_threads = True
        server.serve_forever()


if __name__ == '__main__':
    if len(sys.argv) == 3 and sys.argv[1] == '--server':
        serve(sys.argv[2])
    else:
        acp()
