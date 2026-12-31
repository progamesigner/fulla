-- migrate:up
CREATE TABLE item (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant text NOT NULL,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    removed_at timestamptz
);

CREATE UNIQUE INDEX active_item ON item (tenant, name) WHERE removed_at IS NULL;

CREATE TABLE version (
    item_id bigint REFERENCES item,
    number bigint NOT NULL,
    sealed text NOT NULL,
    writer text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (item_id, number)
);

-- migrate:down
DROP TABLE version;
DROP TABLE item;
