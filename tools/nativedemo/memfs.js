// The file system SnmpLens is given in a browser (design/wasm-demo.md).
//
// Go's syscall package on js/wasm asks globalThis.fs for Node's callback API
// (open, read, write, stat, readdir, rename, link, ...) and wasm_exec.js
// otherwise answers every call ENOSYS. This is that API over a tree in memory:
// the configuration directory the application writes its documents, its MIBs
// and its keys into, gone with the page. A classic script, so that it is in
// place before wasm_exec.js looks for it.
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
      ino: nextIno++, mode, nlink: 1, atimeMs: t, mtimeMs: t, ctimeMs: t,
      data: (mode & S_IFDIR) ? null : new Uint8Array(0), size: 0,
      children: (mode & S_IFDIR) ? new Map() : null,
    };
  };
  const isDir = (n) => (n.mode & S_IFDIR) !== 0;
  const root = make(S_IFDIR | 0o755);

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
        }
        const fd = nextFd++;
        fds.set(fd, { n, flags, pos: 0 });
        return fd;
      });
    },
    close(fd, cb) { call(cb, () => { fdOf(fd); fds.delete(fd); }); },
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
      });
    },
    chmod(path, mode, cb) {
      call(cb, () => {
        const n = find(path);
        n.mode = (n.mode & ~0o7777) | (mode & 0o7777);
      });
    },
    fchmod(fd, mode, cb) {
      call(cb, () => {
        const n = fdOf(fd).n;
        n.mode = (n.mode & ~0o7777) | (mode & 0o7777);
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

  globalThis.fs = fs;
  // What Go asks of the process: no user, a working directory at the root.
  const nosys = () => { throw fail('ENOSYS'); };
  globalThis.process = {
    getuid: () => -1, getgid: () => -1, geteuid: () => -1, getegid: () => -1,
    getgroups: nosys, pid: -1, ppid: -1, umask: nosys, cwd: () => '/', chdir: nosys,
  };
})();
