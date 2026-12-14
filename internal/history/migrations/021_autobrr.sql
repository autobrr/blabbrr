CREATE TABLE autobrr_grants (
    network_id INTEGER PRIMARY KEY REFERENCES networks(id) ON DELETE CASCADE,
    verifier   BLOB NOT NULL UNIQUE CHECK(length(verifier) = 32),
    channels   TEXT NOT NULL
);

CREATE TRIGGER autobrr_reset AFTER UPDATE OF stamp ON account
WHEN NEW.stamp IS NOT OLD.stamp BEGIN
    DELETE FROM autobrr_grants;
END;

CREATE TRIGGER autobrr_rebind AFTER UPDATE OF config ON networks
BEGIN
    DELETE FROM autobrr_grants
    WHERE network_id = OLD.id AND (
        json_extract(OLD.config, '$.config.address', '$.config.tls', '$.config.nick', '$.config.account',
                  '$.config.upstream', '$.secrets.AccountPassword', '$.secrets.ServerPassword')
        IS NOT json_extract(NEW.config, '$.config.address', '$.config.tls', '$.config.nick', '$.config.account',
                  '$.config.upstream', '$.secrets.AccountPassword', '$.secrets.ServerPassword')
        OR EXISTS (
            SELECT value FROM json_each(autobrr_grants.channels)
            EXCEPT
            SELECT json_extract(value, '$.name') FROM json_each(NEW.config, '$.config.channels')
        )
    );
END;
