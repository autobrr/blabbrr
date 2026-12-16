DROP TRIGGER autobrr_rebind;

CREATE TRIGGER autobrr_rebind AFTER UPDATE OF config ON networks
BEGIN
    DELETE FROM autobrr_grants
    WHERE network_id = OLD.id AND (
        json_extract(OLD.config, '$.config.address', '$.config.tls', '$.config.nick', '$.config.account',
                  '$.config.upstream', '$.login')
        IS NOT json_extract(NEW.config, '$.config.address', '$.config.tls', '$.config.nick', '$.config.account',
                  '$.config.upstream', '$.login')
        OR EXISTS (
            SELECT value FROM json_each(autobrr_grants.channels)
            EXCEPT
            SELECT json_extract(value, '$.name') FROM json_each(NEW.config, '$.config.channels')
        )
    );
END;

PRAGMA user_version = 3;
