#!/bin/bash -e
# pi-gen: take over the root file system of the previous stage
if [ ! -d "${ROOTFS_DIR}" ]; then
	copy_previous
fi
