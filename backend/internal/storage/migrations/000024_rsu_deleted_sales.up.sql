-- Company stock tracker (D-069): imported sales the owner deleted, such as
-- shares sold for taxes, so the next import does not bring them back.
CREATE TABLE rsu_deleted_sales (
    import_key TEXT PRIMARY KEY,
    vest_id    INTEGER NOT NULL REFERENCES rsu_vests (id) ON DELETE CASCADE
);
