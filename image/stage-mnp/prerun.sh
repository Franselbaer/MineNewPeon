#!/bin/bash -e
# pi-gen: Wurzeldateisystem der vorherigen Stufe übernehmen
if [ ! -d "${ROOTFS_DIR}" ]; then
	copy_previous
fi
