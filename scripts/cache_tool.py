"""Inspect a Navidrome netease-music KVStore. Deletion requires --apply."""
import argparse
import json
from contextlib import closing
from datetime import datetime
from pathlib import Path
import sqlite3

EXPIRED = "expires_at IS NOT NULL AND julianday(expires_at) <= julianday('now')"


def inspect_value(raw):
    """Show match evidence without printing lyrics or biographies."""
    try:
        item = json.loads(raw)
    except (ValueError, TypeError):
        return "无法解析 JSON"
    if isinstance(item, list):
        return f"{len(item)} 条记录"
    if not isinstance(item, dict):
        return "未知格式"
    fields = {k: item[k] for k in (
        "songId", "artistId", "albumId", "manual", "exactOnly", "matchedTitle",
        "mode", "version", "matchedName", "method",
        "matchedArtist", "matchedAlbum", "durationMs", "path", "url"
    ) if k in item}
    for k in ("text", "translated", "romanized", "artworkUrl", "imageURL"):
        if k in item:
            fields[k] = bool(item[k])
    if not item or any(item.get(k) == 0 for k in ("artistId", "songId")):
        return "未命中（负缓存）"
    return json.dumps(fields, ensure_ascii=False) if fields else "已缓存"


def main():
    parser = argparse.ArgumentParser(description="网易云插件缓存诊断与清理。写入前请停止 Navidrome。")
    parser.add_argument("db", type=Path, help="插件 kvstore.db 文件")
    commands = parser.add_subparsers(dest="action", required=True)
    commands.add_parser("stats", help="按类型统计缓存")
    find = commands.add_parser("find", help="按缓存键或歌曲 ID 查找匹配记录")
    find.add_argument("query")
    delete = commands.add_parser("delete", help="预览删除，传入 --apply 后备份并执行")
    choice = delete.add_mutually_exclusive_group(required=True)
    choice.add_argument("--key", help="完整区分大小写的缓存键")
    choice.add_argument("--expired", action="store_true", help="仅清理过期条目")
    delete.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    db = args.db.resolve(strict=True)
    write = args.action == "delete" and args.apply
    mode = "rw" if write else "ro"
    with closing(sqlite3.connect(db.as_uri() + "?mode=" + mode, uri=True)) as conn:
        cols = {r[1] for r in conn.execute("PRAGMA table_info(kvstore)")}
        if not {"key", "value", "size", "expires_at"} <= cols:
            parser.error("数据库不符合 Navidrome KVStore 结构")
        if args.action == "stats":
            print("类型\t数量\t过期\t字节")
            for row in conn.execute(f"""SELECT substr(key,1,instr(key||':',':')-1),
                    count(*),sum({EXPIRED}),sum(size) FROM kvstore GROUP BY 1 ORDER BY 1"""):
                print(*row, sep="\t")
            return
        if args.action == "find":
            query = args.query.casefold()
            for key, raw, expiry in conn.execute("SELECT key,value,expires_at FROM kvstore ORDER BY key"):
                if query not in key.casefold() and not (query.isdecimal() and key.startswith(("song:", "exact:song:"))):
                    continue
                if query not in key.casefold():
                    try:
                        item = json.loads(raw)
                    except (ValueError, TypeError):
                        continue
                    if not isinstance(item, dict) or str(item.get("songId")) != query:
                        continue
                print(key, expiry or "长期", inspect_value(raw), sep="\t")
            return
        where, params = ("key = ?", (args.key,))
        if args.expired:
            cutoff = conn.execute("SELECT julianday('now')").fetchone()[0]
            where, params = "julianday(expires_at) <= ?", (cutoff,)
        if write:
            # Freeze the selection and backup at the same snapshot.
            conn.execute("BEGIN IMMEDIATE")
        count = conn.execute("SELECT count(*) FROM kvstore WHERE " + where, params).fetchone()[0]
        print(f"选中 {count} 条缓存")
        if not write or not count:
            if not write:
                print("仅预览。确认后停止 Navidrome，再追加 --apply。")
            return
        backup = db.with_name(db.name + datetime.now().strftime(".%Y%m%d-%H%M%S-%f.bak"))
        backup.touch(mode=0o600, exist_ok=False)
        with closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)) as src, closing(sqlite3.connect(backup)) as dest:
            src.backup(dest)
        print(f"备份已保存到 {backup}")
        with conn:
            deleted = conn.execute("DELETE FROM kvstore WHERE " + where, params).rowcount
        print(f"已删除 {deleted} 条缓存")


if __name__ == "__main__":
    main()
