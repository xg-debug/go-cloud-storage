"""Offline migration rehearsal, only called inside the disposable smoke project.
Uses the actual legacy DDL and explicit column lists. Never takes production DSNs.
"""
from pathlib import Path

TABLES = [
    'user', 'file', 'storage_quota',
    'favorite', 'recycle_bin', 'share',
    'notification',
]
SOURCE = 'cloudbox_rehearsal_legacy'
TARGET = 'cloudbox'


def run(sql, stop, start, roles, verify):
    print('Rehearsing offline legacy-to-cloudbox migration in disposable databases...', flush=True)
    for role in reversed(roles):
        stop(role)
    assert sql(TARGET, 'SELECT COUNT(*) FROM object_deletion').stdout.strip() == '0', 'pending object cleanup must not be dropped'
    sql('mysql', f'CREATE DATABASE `{SOURCE}`')
    ddl = (Path(__file__).resolve().parents[2] / 'db.sql').read_text()
    sql(SOURCE, ddl)

    def columns(database, table):
        query = f"SELECT COLUMN_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='{database}' AND TABLE_NAME='{table}' AND GENERATION_EXPRESSION = '' ORDER BY ORDINAL_POSITION"
        return sql(database, query).stdout.strip().splitlines()

    fields = {}
    for table in TABLES:
        names = [c for c in columns(TARGET, table) if c in columns(SOURCE, table)]
        fields[table] = ','.join('`' + name + '`' for name in names)
        cols = fields[table]
        sql(SOURCE, f'SET FOREIGN_KEY_CHECKS=0; INSERT INTO `{table}` ({cols}) SELECT {cols} FROM `{TARGET}`.`{table}`; SET FOREIGN_KEY_CHECKS=1;')

    date_precision = {}
    for table in TABLES:
        rows = sql(SOURCE, f"SELECT COLUMN_NAME,DATETIME_PRECISION FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='{SOURCE}' AND TABLE_NAME='{table}' AND DATA_TYPE IN ('datetime','timestamp')").stdout.strip().splitlines()
        date_precision[table] = {row.split('\t')[0]: int(row.split('\t')[1]) for row in rows}

    def projection(table):
        expressions = []
        for field in fields[table].split(','):
            precision = date_precision[table].get(field.strip('`'))
            expressions.append(field if precision is None else f"LEFT(DATE_FORMAT({field},'%Y-%m-%d %H:%i:%s.%f'),{19 if precision==0 else 20+precision})")
        return ','.join(expressions)

    def snapshot(database, table):
        cols = projection(table)
        return sql(database, f'SELECT HEX(CAST(JSON_ARRAY({cols}) AS CHAR)) FROM `{table}` ORDER BY {"user_id" if table=="storage_quota" else "id"}').stdout

    expected = {table: snapshot(SOURCE, table) for table in TABLES}
    for table in TABLES:
        sql(TARGET, f'DELETE FROM `{table}`')
    for table in ['event_outbox', 'event_inbox']:
        sql(TARGET, f'DELETE FROM `{table}`')
    statements = []
    for table in TABLES:
        cols = fields[table]
        statements.append(f'INSERT INTO `{TARGET}`.`{table}` ({cols}) SELECT {cols} FROM `{SOURCE}`.`{table}`')
    sql(SOURCE, 'START TRANSACTION;' + ';'.join(statements) + ';COMMIT;')
    for table in TABLES:
        assert snapshot(TARGET, table) == expected[table], f'migration changed {table}'
    assert sql(TARGET, 'SELECT COUNT(*) FROM file f LEFT JOIN file p ON f.parent_id=p.id WHERE f.parent_id IS NOT NULL AND p.id IS NULL').stdout.strip() == '0'
    assert sql(TARGET, 'SELECT COUNT(*) FROM storage_quota q WHERE q.used != (SELECT COALESCE(SUM(size),0) FROM file f WHERE f.user_id=q.user_id AND f.is_dir=0)').stdout.strip() == '0'
    for role in roles:
        start(role)
    verify()
    for role in reversed(roles):
        stop(role)
    rollback = 'cloudbox_rehearsal_rollback'
    sql('mysql', f'CREATE DATABASE `{rollback}`')
    sql(rollback, ddl)
    for table in TABLES:
        cols = fields[table]
        sql(rollback, f'SET FOREIGN_KEY_CHECKS=0; INSERT INTO `{table}` ({cols}) SELECT {projection(table)} FROM `{TARGET}`.`{table}`; SET FOREIGN_KEY_CHECKS=1;')
        assert snapshot(rollback, table) == snapshot(TARGET, table), f'reverse copy changed {table}'
    assert sql(rollback, 'SELECT COUNT(*) FROM file f LEFT JOIN user u ON f.user_id=u.id WHERE u.id IS NULL').stdout.strip() == '0'
    assert sql(rollback, 'SELECT COUNT(*) FROM share s LEFT JOIN file f ON s.file_id=f.id WHERE f.id IS NULL').stdout.strip() == '0'
    assert sql(rollback, f'SELECT COUNT(*) FROM file f JOIN `{TARGET}`.file t ON BINARY t.id=BINARY f.id WHERE NOT(BINARY f.oss_object_key <=> BINARY t.oss_object_key) OR NOT(BINARY f.file_hash <=> BINARY t.file_hash) OR f.size != t.size').stdout.strip() == '0'
    for table in TABLES:
        assert snapshot(SOURCE, table) == expected[table], 'source changed during migration'
    for role in roles:
        start(role)
    print('PASS: legacy DDL import, row-by-row forward comparison, business checks and reverse-copy rehearsal (not a production rollback).', flush=True)
