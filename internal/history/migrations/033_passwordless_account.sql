ALTER TABLE account ADD COLUMN has_password INTEGER
    GENERATED ALWAYS AS (password_hash <> '!') VIRTUAL;
