-- +goose Up
ALTER TABLE businesses
    ADD COLUMN phone_e164 text,
    ADD COLUMN whatsapp_e164 text;

ALTER TABLE businesses
    ADD CONSTRAINT businesses_phone_e164_check
        CHECK (phone_e164 IS NULL OR phone_e164 ~ '^\+[1-9][0-9]{7,14}$'),
    ADD CONSTRAINT businesses_whatsapp_e164_check
        CHECK (whatsapp_e164 IS NULL OR whatsapp_e164 ~ '^\+[1-9][0-9]{7,14}$');

ALTER TABLE users DROP CONSTRAINT users_business_id_fkey;
ALTER TABLE users ADD CONSTRAINT users_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id) ON DELETE CASCADE;

ALTER TABLE staff DROP CONSTRAINT staff_business_id_fkey;
ALTER TABLE staff ADD CONSTRAINT staff_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id) ON DELETE CASCADE;

ALTER TABLE services DROP CONSTRAINT services_business_id_fkey;
ALTER TABLE services ADD CONSTRAINT services_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id) ON DELETE CASCADE;

ALTER TABLE clients DROP CONSTRAINT clients_business_id_fkey;
ALTER TABLE clients ADD CONSTRAINT clients_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id) ON DELETE CASCADE;

ALTER TABLE staff DROP CONSTRAINT staff_user_id_fkey;
ALTER TABLE staff ADD CONSTRAINT staff_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE staff DROP CONSTRAINT staff_user_id_fkey;
ALTER TABLE staff ADD CONSTRAINT staff_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users (id);

ALTER TABLE clients DROP CONSTRAINT clients_business_id_fkey;
ALTER TABLE clients ADD CONSTRAINT clients_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id);

ALTER TABLE services DROP CONSTRAINT services_business_id_fkey;
ALTER TABLE services ADD CONSTRAINT services_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id);

ALTER TABLE staff DROP CONSTRAINT staff_business_id_fkey;
ALTER TABLE staff ADD CONSTRAINT staff_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id);

ALTER TABLE users DROP CONSTRAINT users_business_id_fkey;
ALTER TABLE users ADD CONSTRAINT users_business_id_fkey
    FOREIGN KEY (business_id) REFERENCES businesses (id);

ALTER TABLE businesses
    DROP CONSTRAINT businesses_whatsapp_e164_check,
    DROP CONSTRAINT businesses_phone_e164_check;

ALTER TABLE businesses
    DROP COLUMN whatsapp_e164,
    DROP COLUMN phone_e164;
