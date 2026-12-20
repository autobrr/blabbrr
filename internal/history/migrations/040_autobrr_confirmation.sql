ALTER TABLE autobrr_grants ADD COLUMN revision TEXT NOT NULL DEFAULT '';
UPDATE autobrr_grants SET revision = hex(randomblob(16));

CREATE TRIGGER autobrr_issued AFTER INSERT ON autobrr_grants
BEGIN
    UPDATE autobrr_grants SET revision = hex(randomblob(16)) WHERE network_id = NEW.network_id;
END;

CREATE TRIGGER autobrr_replaced AFTER UPDATE OF verifier ON autobrr_grants
BEGIN
    UPDATE autobrr_grants SET revision = hex(randomblob(16)) WHERE network_id = NEW.network_id;
END;
