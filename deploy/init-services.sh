#!/bin/sh
(
set -eu
# This script runs only when MySQL initializes an EMPTY dedicated volume.
# NO_BACKSLASH_ESCAPES + quote doubling permits arbitrary password characters.
escape_sql() { printf '%s' "$1" | sed "s/'/''/g"; }
db_password=$(escape_sql "${GCS_DB_PASSWORD}")
MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot <<SQL
SET SESSION sql_mode='NO_BACKSLASH_ESCAPES';
CREATE DATABASE cloudbox CHARACTER SET utf8mb4;
CREATE USER 'cloudbox'@'%' IDENTIFIED BY '$db_password';
GRANT ALL ON cloudbox.* TO 'cloudbox'@'%';
SQL

)
