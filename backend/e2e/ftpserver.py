# SPDX-License-Identifier: GPL-3.0-or-later
import sys

from pyftpdlib.authorizers import DummyAuthorizer
from pyftpdlib.handlers import FTPHandler
from pyftpdlib.servers import FTPServer

folder, mode = sys.argv[1:3]
authorizer = DummyAuthorizer()
authorizer.add_user('tester', 'test ž', folder, perm='elradfmwMT')
authorizer.add_anonymous(folder)
handler = FTPHandler
if mode == 'tls':
    from pyftpdlib.handlers import TLS_FTPHandler

    handler = TLS_FTPHandler
    handler.certfile = sys.argv[3]
    handler.tls_control_required = handler.tls_data_required = True
if mode == 'old':
    class OldFTP(FTPHandler):
        def ftp_LIST(self, path):
            print('LIST', file=sys.stderr, flush=True)
            return super().ftp_LIST(path)

    handler = OldFTP
    for command in ('MLSD', 'MLST', 'MFMT'):
        handler.proto_cmds.pop(command, None)
handler.authorizer = authorizer
server = FTPServer(('127.0.0.1', 0), handler)
if mode == 'old':
    server.max_cons, server.max_cons_per_ip = 3, 2
print(server.socket.getsockname()[1], flush=True)
server.serve_forever()
