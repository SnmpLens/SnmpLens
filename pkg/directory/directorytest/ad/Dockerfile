FROM debian:13-slim
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends samba-ad-dc samba-ad-provision samba-dsdb-modules samba-vfs-modules winbind ldb-tools && rm -rf /var/lib/apt/lists/*
COPY start.sh /start.sh
CMD ["/bin/bash", "/start.sh"]
