// The file system SnmpLens is given in a browser (design/wasm-demo.md).
//
// Go's syscall package on js/wasm asks globalThis.fs for Node's callback API
// (open, read, write, stat, readdir, rename, link, ...) and wasm_exec.js
// otherwise answers every call ENOSYS. This is that API over a tree in memory:
// the configuration directory the application writes its documents, its MIBs
// and its keys into. A classic script, so that it is in place before
// wasm_exec.js looks for it.
//
// Two places in it are the browser's. What is under the directory fs.keep
// opens is kept in IndexedDB, a file at a time as it changes, and put back on
// the next visit: the demo is somebody's own until they start over. And a file
// written under /tmp/Downloads/ is handed to the browser as a download when it
// is closed: where a dialog that saves answers (internal/native/browser_js.go).
(() => {
  'use strict';

  const S_IFDIR = 0o040000;
  const S_IFREG = 0o100000;
  // Linux's numbers, which Go maps back to its own flags.
  const constants = {
    O_RDONLY: 0, O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_EXCL: 128, O_TRUNC: 512,
    O_APPEND: 1024, O_DIRECTORY: 65536,
  };

  let nextIno = 1;
  const make = (mode) => {
    const t = Date.now();
    return {
      ino: nextIno++, mode, nlink: 1, atimeMs: t, mtimeMs: t, ctimeMs: t, ver: 0,
      data: (mode & S_IFDIR) ? null : new Uint8Array(0), size: 0,
      children: (mode & S_IFDIR) ? new Map() : null,
    };
  };
  const isDir = (n) => (n.mode & S_IFDIR) !== 0;
  const root = make(S_IFDIR | 0o755);

  // changed says the tree changed since it was last kept, and a node's ver
  // counts the changes to its content and its mode (see keep, below).
  let changed = false;
  const touched = (n) => {
    if (n) n.ver++;
    changed = true;
  };

  const fail = (code) => Object.assign(new Error(code), { code });

  // parts is an absolute path's names, . and .. resolved.
  const parts = (path) => {
    if (typeof path !== 'string' || !path.startsWith('/')) throw fail('ENOENT');
    const out = [];
    for (const p of path.split('/')) {
      if (p === '' || p === '.') continue;
      if (p === '..') out.pop(); else out.push(p);
    }
    return out;
  };
  const walk = (names) => {
    let n = root;
    for (const name of names) {
      if (!isDir(n)) throw fail('ENOTDIR');
      n = n.children.get(name);
      if (!n) throw fail('ENOENT');
    }
    return n;
  };
  const find = (path) => walk(parts(path));
  // parentOf is the directory a path's last name is in, and that name.
  const parentOf = (path) => {
    const names = parts(path);
    if (names.length === 0) throw fail('EEXIST');
    const name = names.pop();
    const dir = walk(names);
    if (!isDir(dir)) throw fail('ENOTDIR');
    return [dir, name];
  };

  const stat = (n) => ({
    dev: 1, ino: n.ino, mode: n.mode, nlink: n.nlink, uid: 0, gid: 0, rdev: 0,
    size: isDir(n) ? 4096 : n.size, blksize: 4096, blocks: Math.ceil((isDir(n) ? 4096 : n.size) / 512),
    atimeMs: n.atimeMs, mtimeMs: n.mtimeMs, ctimeMs: n.ctimeMs,
    isDirectory: () => isDir(n),
  });

  const resize = (n, size) => {
    if (size > n.data.length) {
      const grown = new Uint8Array(Math.max(size, n.data.length * 2, 256));
      grown.set(n.data.subarray(0, n.size));
      n.data = grown;
    } else if (size < n.size) {
      n.data.fill(0, size, n.size);
    }
    n.size = size;
    n.mtimeMs = n.ctimeMs = Date.now();
    touched(n);
  };

  const fds = new Map();
  let nextFd = 3;
  const fdOf = (fd) => {
    const f = fds.get(fd);
    if (!f) throw fail('EBADF');
    return f;
  };

  // What Go writes to its standard output and error goes to the console, a
  // line at a time, as wasm_exec.js writes it.
  const decoder = new TextDecoder('utf-8');
  let pending = '';
  const console_ = (buf) => {
    pending += decoder.decode(buf);
    const nl = pending.lastIndexOf('\n');
    if (nl !== -1) {
      console.log(pending.slice(0, nl));
      pending = pending.slice(nl + 1);
    }
    return buf.length;
  };

  // call answers a callback as Node does, from what f returns or throws.
  const call = (cb, f) => {
    let result;
    try {
      result = f();
    } catch (e) {
      cb(e.code ? e : fail('EIO'));
      return;
    }
    cb(null, result);
  };

  const fs = {
    constants,
    writeSync(fd, buf) {
      if (fd === 1 || fd === 2) return console_(buf);
      throw fail('EBADF');
    },
    open(path, flags, mode, cb) {
      call(cb, () => {
        let n = null;
        try { n = find(path); } catch (e) { if (e.code !== 'ENOENT') throw e; }
        if (n) {
          if ((flags & constants.O_CREAT) && (flags & constants.O_EXCL)) throw fail('EEXIST');
          if (isDir(n) && (flags & (constants.O_WRONLY | constants.O_RDWR))) throw fail('EISDIR');
          if ((flags & constants.O_DIRECTORY) && !isDir(n)) throw fail('ENOTDIR');
          if ((flags & constants.O_TRUNC) && !isDir(n)) resize(n, 0);
        } else {
          if (!(flags & constants.O_CREAT)) throw fail('ENOENT');
          const [dir, name] = parentOf(path);
          n = make(S_IFREG | (mode & 0o777));
          dir.children.set(name, n);
          dir.mtimeMs = Date.now();
          touched();
        }
        const fd = nextFd++;
        fds.set(fd, { n, flags, pos: 0, path });
        return fd;
      });
    },
    close(fd, cb) {
      call(cb, () => {
        const f = fdOf(fd);
        fds.delete(fd);
        if ((f.flags & (constants.O_WRONLY | constants.O_RDWR)) && f.path.startsWith(DOWNLOADS)) download(f.path, f.n);
      });
    },
    read(fd, buffer, offset, length, position, cb) {
      call(cb, () => {
        const f = fdOf(fd);
        if (isDir(f.n)) throw fail('EISDIR');
        const at = position === null || position === undefined ? f.pos : position;
        const count = Math.max(0, Math.min(length, f.n.size - at));
        buffer.set(f.n.data.subarray(at, at + count), offset);
        if (position === null || position === undefined) f.pos += count;
        f.n.atimeMs = Date.now();
        return count;
      });
    },
    write(fd, buffer, offset, length, position, cb) {
      if (fd === 1 || fd === 2) {
        call(cb, () => console_(buffer.subarray(offset, offset + length)));
        return;
      }
      call(cb, () => {
        const f = fdOf(fd);
        if (!(f.flags & (constants.O_WRONLY | constants.O_RDWR))) throw fail('EBADF');
        let at = position === null || position === undefined ? f.pos : position;
        if (f.flags & constants.O_APPEND) at = f.n.size;
        if (at + length > f.n.size) resize(f.n, at + length);
        f.n.data.set(buffer.subarray(offset, offset + length), at);
        f.n.mtimeMs = f.n.ctimeMs = Date.now();
        touched(f.n);
        if (position === null || position === undefined) f.pos = at + length;
        return length;
      });
    },
    fstat(fd, cb) { call(cb, () => stat(fdOf(fd).n)); },
    stat(path, cb) { call(cb, () => stat(find(path))); },
    lstat(path, cb) { call(cb, () => stat(find(path))); },
    fsync(fd, cb) { call(cb, () => { fdOf(fd); }); },
    ftruncate(fd, size, cb) { call(cb, () => resize(fdOf(fd).n, size)); },
    truncate(path, size, cb) {
      call(cb, () => {
        const n = find(path);
        if (isDir(n)) throw fail('EISDIR');
        resize(n, size);
      });
    },
    mkdir(path, perm, cb) {
      call(cb, () => {
        const [dir, name] = parentOf(path);
        if (dir.children.has(name)) throw fail('EEXIST');
        dir.children.set(name, make(S_IFDIR | (perm & 0o777)));
        dir.mtimeMs = Date.now();
        touched();
      });
    },
    readdir(path, cb) {
      call(cb, () => {
        const n = find(path);
        if (!isDir(n)) throw fail('ENOTDIR');
        return [...n.children.keys()];
      });
    },
    rename(from, to, cb) {
      call(cb, () => {
        const [src, name] = parentOf(from);
        const n = src.children.get(name);
        if (!n) throw fail('ENOENT');
        const [dst, newName] = parentOf(to);
        const there = dst.children.get(newName);
        if (there && there !== n) {
          if (isDir(there) && !isDir(n)) throw fail('EISDIR');
          if (!isDir(there) && isDir(n)) throw fail('ENOTDIR');
          if (isDir(there) && there.children.size > 0) throw fail('ENOTEMPTY');
        }
        src.children.delete(name);
        dst.children.set(newName, n);
        src.mtimeMs = dst.mtimeMs = n.ctimeMs = Date.now();
        touched();
      });
    },
    unlink(path, cb) {
      call(cb, () => {
        const [dir, name] = parentOf(path);
        const n = dir.children.get(name);
        if (!n) throw fail('ENOENT');
        if (isDir(n)) throw fail('EISDIR');
        dir.children.delete(name);
        n.nlink--;
        dir.mtimeMs = Date.now();
        touched();
      });
    },
    rmdir(path, cb) {
      call(cb, () => {
        const [dir, name] = parentOf(path);
        const n = dir.children.get(name);
        if (!n) throw fail('ENOENT');
        if (!isDir(n)) throw fail('ENOTDIR');
        if (n.children.size > 0) throw fail('ENOTEMPTY');
        dir.children.delete(name);
        dir.mtimeMs = Date.now();
        touched();
      });
    },
    link(existing, path, cb) {
      call(cb, () => {
        const n = find(existing);
        if (isDir(n)) throw fail('EPERM');
        const [dir, name] = parentOf(path);
        if (dir.children.has(name)) throw fail('EEXIST');
        dir.children.set(name, n);
        n.nlink++;
        n.ctimeMs = Date.now();
        touched();
      });
    },
    chmod(path, mode, cb) {
      call(cb, () => {
        const n = find(path);
        n.mode = (n.mode & ~0o7777) | (mode & 0o7777);
        touched(n);
      });
    },
    fchmod(fd, mode, cb) {
      call(cb, () => {
        const n = fdOf(fd).n;
        n.mode = (n.mode & ~0o7777) | (mode & 0o7777);
        touched(n);
      });
    },
    chown(path, uid, gid, cb) { call(cb, () => { find(path); }); },
    fchown(fd, uid, gid, cb) { call(cb, () => { fdOf(fd); }); },
    lchown(path, uid, gid, cb) { call(cb, () => { find(path); }); },
    utimes(path, atime, mtime, cb) {
      call(cb, () => {
        const n = find(path);
        n.atimeMs = atime * 1000;
        n.mtimeMs = mtime * 1000;
        touched(n);
      });
    },
    symlink(target, path, cb) { cb(fail('ENOSYS')); },
    readlink(path, cb) { cb(fail('EINVAL')); },
  };

  // writeFile is the page's own: what it puts in place before Go starts.
  fs.writeFileSync = (path, text) => {
    const names = parts(path);
    let dir = root;
    for (const name of names.slice(0, -1)) {
      let next = dir.children.get(name);
      if (!next) {
        next = make(S_IFDIR | 0o700);
        dir.children.set(name, next);
      }
      dir = next;
    }
    const n = make(S_IFREG | 0o600);
    const bytes = new TextEncoder().encode(text);
    resize(n, bytes.length);
    n.data.set(bytes);
    dir.children.set(names[names.length - 1], n);
  };
  fs.mkdirSync = (path) => {
    let dir = root;
    for (const name of parts(path)) {
      let next = dir.children.get(name);
      if (!next) {
        next = make(S_IFDIR | 0o755);
        dir.children.set(name, next);
      }
      dir = next;
    }
  };

  // --- downloads ----------------------------------------------------------

  // A dialog that saves answers a path under DOWNLOADS, and what is written
  // there reaches the browser as a download once the file is closed: the code
  // that writes an export or a backup is the desktop's, unchanged.
  const DOWNLOADS = '/tmp/Downloads/';
  const download = (path, n) => {
    const blob = new Blob([n.data.slice(0, n.size)]);
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = path.slice(path.lastIndexOf('/') + 1);
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
  };

  // --- what is kept ----------------------------------------------------------

  // Each file and directory under the directory kept is a record of its own,
  // by path, so that what changed is all that is written: a database written
  // back every few seconds does not write the MIBs again with it. kept is what
  // the store holds, by path: the node it was written from and its ver then.
  const DB_NAME = 'snmplens-demo';
  const STORE = 'files';
  let db = null;
  let under = null;
  let timer = 0;
  let writing = false;
  const kept = new Map();

  const request = (r) => new Promise((resolve, reject) => {
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });

  // nodes lists every node under the directory kept, by path, the directory
  // first.
  const nodes = () => {
    const out = new Map();
    let top;
    try { top = find(under); } catch { return out; }
    const visit = (path, n) => {
      out.set(path, n);
      if (isDir(n)) for (const [name, c] of n.children) visit(`${path}/${name}`, c);
    };
    visit(under, top);
    return out;
  };

  // flush writes what changed since the last time, in one transaction, and
  // takes the next change as a reason to write again.
  const flush = () => new Promise((resolve) => {
    if (!db || !changed || writing) { resolve(); return; }
    changed = false;
    const now = nodes();
    const puts = [];
    for (const [path, n] of now) {
      const was = kept.get(path);
      if (was && was.n === n && was.ver === n.ver) continue;
      puts.push({ path, n, ver: n.ver, record: {
        path, dir: isDir(n), mode: n.mode, mtimeMs: n.mtimeMs,
        data: isDir(n) ? null : n.data.slice(0, n.size),
      } });
    }
    const gone = [...kept.keys()].filter((path) => !now.has(path));
    if (!puts.length && !gone.length) { resolve(); return; }
    writing = true;
    const tx = db.transaction(STORE, 'readwrite');
    const store = tx.objectStore(STORE);
    for (const p of puts) store.put(p.record);
    for (const path of gone) store.delete(path);
    tx.oncomplete = () => {
      for (const p of puts) kept.set(p.path, { n: p.n, ver: p.ver });
      for (const path of gone) kept.delete(path);
      writing = false;
      resolve();
    };
    tx.onerror = tx.onabort = () => {
      console.warn('SnmpLens: what changed could not be kept in this browser', tx.error);
      writing = false;
      changed = true;
      resolve();
    };
  });

  fs.keep = {
    // open puts back what the store holds under dir, before anything is
    // written there, and says how many files and directories it put back.
    async open(dir) {
      under = dir;
      const opening = indexedDB.open(DB_NAME, 1);
      opening.onupgradeneeded = () => opening.result.createObjectStore(STORE, { keyPath: 'path' });
      db = await request(opening);
      const records = await request(db.transaction(STORE).objectStore(STORE).getAll());
      // Parents before what they hold.
      records.sort((a, b) => a.path.split('/').length - b.path.split('/').length);
      for (const r of records) {
        const names = parts(r.path);
        let dir = root;
        for (const name of names.slice(0, -1)) {
          let next = dir.children.get(name);
          if (!next) {
            next = make(S_IFDIR | 0o700);
            dir.children.set(name, next);
          }
          dir = next;
        }
        const name = names[names.length - 1];
        let n = name === undefined ? root : dir.children.get(name);
        if (!n) {
          n = make(r.mode);
          dir.children.set(name, n);
        }
        n.mode = r.mode;
        n.mtimeMs = r.mtimeMs;
        if (!r.dir) {
          n.data = new Uint8Array(r.data);
          n.size = r.data.length;
        }
        kept.set(r.path, { n, ver: n.ver });
      }
      return records.length;
    },
    // start writes what changes from now on: every two seconds, and when the
    // page is hidden or left.
    start() {
      timer = setInterval(flush, 2000);
      const now = () => { flush(); };
      document.addEventListener('visibilitychange', () => { if (document.hidden) now(); });
      addEventListener('pagehide', now);
    },
    flush,
    // forget stops keeping and deletes what was kept, for a page that starts
    // over and reloads.
    async forget() {
      clearInterval(timer);
      const was = db;
      db = null;
      if (was) was.close();
      await request(indexedDB.deleteDatabase(DB_NAME));
    },
  };

  // readText is the page's own, for its checks (tools/nativedemo.mjs --check).
  fs.readText = (path) => {
    const n = find(path);
    return new TextDecoder().decode(n.data.subarray(0, n.size));
  };

  globalThis.fs = fs;
  // What Go asks of the process: no user, a working directory at the root.
  const nosys = () => { throw fail('ENOSYS'); };
  globalThis.process = {
    getuid: () => -1, getgid: () => -1, geteuid: () => -1, getegid: () => -1,
    getgroups: nosys, pid: -1, ppid: -1, umask: nosys, cwd: () => '/', chdir: nosys,
  };
})();
