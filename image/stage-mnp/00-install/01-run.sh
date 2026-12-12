#!/bin/bash -e
# pi-gen-Stufe: installiert Daemon, BFGMiner und systemd-Dienst. Die Dateien in files/ legt die Pipeline vor dem Bau ab.
install -d "${ROOTFS_DIR}/usr/local/bin" "${ROOTFS_DIR}/etc/minenewpeon" "${ROOTFS_DIR}/var/lib/minenewpeon"
install -m 755 files/minenewpeon "${ROOTFS_DIR}/usr/local/bin/minenewpeon"
# mitgelieferte BFGMiner-Version, schreibgeschützt in der Wurzel
BFG_VERSION=$(cat files/bfgminer.version)
install -d "${ROOTFS_DIR}/opt/minenewpeon/miners/bfgminer/${BFG_VERSION}"
tar -xzf files/bfgminer.tar.gz -C "${ROOTFS_DIR}/opt/minenewpeon/miners/bfgminer/${BFG_VERSION}" --strip-components=2
ln -sfn "${BFG_VERSION}" "${ROOTFS_DIR}/opt/minenewpeon/miners/bfgminer/current"
install -m 644 files/config.json "${ROOTFS_DIR}/etc/minenewpeon/config.json"
install -m 644 files/minenewpeon.service "${ROOTFS_DIR}/etc/systemd/system/minenewpeon.service"
on_chroot << CHEOF
systemctl enable minenewpeon.service
CHEOF
