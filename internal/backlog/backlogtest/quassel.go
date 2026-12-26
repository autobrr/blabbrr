package backlogtest

import "strings"

func QuasselAccount(postgres bool) string {
	version, id, flag, blob := "32", "INTEGER", "INTEGER", "BLOB"
	if postgres {
		version, id, flag, blob = "31", "BIGINT", "BOOLEAN", "BYTEA"
	}
	return strings.NewReplacer("{version}", version, "{id}", id, "{flag}", flag, "{blob}", blob).Replace(quasselAccount)
}

const quasselAccount = `
CREATE TABLE coreinfo(key TEXT PRIMARY KEY, value TEXT);
INSERT INTO coreinfo VALUES('schemaversion','{version}');
CREATE TABLE quasseluser(userid INTEGER PRIMARY KEY, username TEXT, password TEXT);
CREATE TABLE identity(identityid INTEGER PRIMARY KEY, userid INTEGER, identityname TEXT, realname TEXT, ident TEXT, sslcert {blob}, sslkey {blob});
CREATE TABLE identity_nick(nickid INTEGER PRIMARY KEY, identityid INTEGER, nick TEXT);
CREATE TABLE network(networkid INTEGER PRIMARY KEY, userid INTEGER, networkname TEXT, identityid INTEGER, perform TEXT,
 useautoidentify {flag}, autoidentifyservice TEXT, autoidentifypassword TEXT, usesasl {flag}, saslaccount TEXT, saslpassword TEXT, connected {flag});
CREATE TABLE ircserver(serverid INTEGER PRIMARY KEY, userid INTEGER, networkid INTEGER, hostname TEXT, port INTEGER, password TEXT,
 ssl {flag}, sslverify {flag}, useproxy {flag});
CREATE TABLE buffer(bufferid INTEGER PRIMARY KEY, userid INTEGER, networkid INTEGER, buffername TEXT, buffertype INTEGER,
 lastseenmsgid {id}, key TEXT, joined {flag}, cipher TEXT);
CREATE TABLE sender(senderid {id} PRIMARY KEY, sender TEXT);
CREATE TABLE backlog(messageid {id} PRIMARY KEY, time {id}, bufferid INTEGER, type INTEGER, flags INTEGER, senderid {id}, senderprefixes TEXT, message TEXT);
CREATE INDEX backlog_bufferid_idx ON backlog(bufferid);
INSERT INTO quasseluser VALUES(1,'soup','hash'),(2,'mira','hash');
INSERT INTO identity VALUES(1,1,'Main','Soup Ladle','ladle',NULL,NULL),(2,1,'Cert','Soup','soup','certificate','private'),(3,2,'Other','Mira','mira',NULL,NULL);
INSERT INTO identity_nick VALUES(1,1,'soup'),(2,1,'soup_'),(3,2,'soup'),(4,3,'mira');
INSERT INTO network VALUES
 (1,1,'Libera',1,'/msg Gatekeeper !invite soup door-key
/join #extra,#locked extra-key
/mode soup +x','0',NULL,NULL,'1','soup','sasl-secret','1'),
 (2,1,'Harbor',2,NULL,'1','NickServ','nick-secret','0','stale','stale','0'),
 (3,1,'Empty',1,NULL,'0',NULL,NULL,'0',NULL,NULL,'1'),
 (4,2,'Libera',3,NULL,'0',NULL,NULL,'0',NULL,NULL,'1');
INSERT INTO ircserver VALUES
 (1,1,1,'irc.libera.test',6697,NULL,'1','1','0'),
 (2,1,1,'irc2.libera.test',6697,NULL,'1','1','0'),
 (3,1,2,'irc.harbor.test',7000,'server-pass','1','0','1'),
 (4,2,4,'irc.other.test',6667,NULL,'0','0','0');
INSERT INTO buffer VALUES
 (1,1,1,'',1,1,NULL,'0',NULL),
 (2,1,1,'#lounge',2,4,NULL,'1',NULL),
 (3,1,1,'#vault',2,0,'open-sesame','1',NULL),
 (4,1,1,'#old',2,5,NULL,'0',NULL),
 (5,1,1,'Mira',4,8,NULL,'0','abcd'),
 (6,1,1,'group',8,0,NULL,'0',NULL),
 (7,1,1,'#silent',2,0,NULL,'0',NULL),
 (8,1,2,'#dock',2,10,NULL,'1',NULL),
 (9,2,4,'#secret',2,0,NULL,'1',NULL);
INSERT INTO sender VALUES(1,'mira!m@host.test'),(2,'soup!s@host.test'),(3,'');
INSERT INTO backlog VALUES
 (1,1711850000000,1,1024,0,3,'','Welcome'),
 (2,1711850001000,2,32,0,1,'','#lounge'),
 (3,1711850002000,2,1,0,1,'@','evening all'),
 (4,1711850003000,2,1,1,2,'','hello mira'),
 (5,1711850004000,4,1,0,1,'','from a channel that was left'),
 (6,1711850005000,2,1,2,1,'@','soup: ping'),
 (7,1711850006000,9,1,0,1,'','another account'),
 (8,1711850007000,5,1,0,1,'','private hello'),
 (9,1711850008000,6,1,0,1,'','group chat'),
 (10,1711850009000,8,1,0,1,'','on the dock'),
 (11,1711850010000,2,8192,0,1,'','day changed'),
 (12,1711850011000,2,4,0,1,'','waves');
`
