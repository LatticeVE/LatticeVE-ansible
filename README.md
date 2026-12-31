# LatticeVE Ansible lab testbed

This repository provisions a three-VM lab testbed for LatticeVE: one
controller (`lve-ctrl`), two compute hosts (`lve-host-1`, `lve-host-2`), and
shared NFS storage exported from the controller. It is **not** a production
deployment playbook.

## Scope and lab-only choices

- `01-hypervisor.yml` targets an AlmaLinux/RHEL-family KVM host using `dnf`,
  NetworkManager (`nmcli`), firewalld, libvirt, and xorriso. Review the VM specs,
  NIC names, MACs, and addresses in the playbook and `inventory.ini` before
  running it. The bridge migration temporarily drops the hypervisor uplink.
- Nested virtualization must be enabled on the hypervisor so compute VMs expose
  `/dev/kvm` (`kvm_intel.nested=1` / `kvm_amd.nested=1`); the playbook verifies
  `/dev/kvm` inside compute VMs.
- NFS exports use `no_root_squash` so QEMU can create VM disks on the shared
  pool. Access is limited to the lab management and LAN subnets.
- OVN uses plaintext TCP connections on the management network (`6641/tcp`,
  `6642/tcp`) and plaintext Geneve (`6081/udp`). Firewalld rules restrict these
  ports to `10.88.0.0/24`, and PostgreSQL listens on the management IP with
  `scram-sha-256`. Do not expose this network to untrusted hosts.
- The controller uses a self-signed lab root CA generated under
  `/etc/latticeve/pki`. The controller certificate file contains the leaf plus
  the lab CA so Firecracker k3s callback verification can trust it via MMDS.
  Local RPMs are installed with GPG checking disabled; they are lab builds, not
  signed release artifacts.
- Authentication uses LatticeVE's native local administrator account
  (`latticeve create-admin --username admin`, password stored root-only at
  `/etc/latticeve/admin.pass` mode `0600`). You can add OIDC/SSO providers
  later from **Cluster → OIDC Providers** in the console.
- NFSv4 (`2049/tcp`) is opened from the management subnet on the controller.
- `ansible.cfg` sets `host_key_checking = False` and `inventory.ini.example`
  uses `StrictHostKeyChecking=no` for ephemeral lab VMs.

## Prerequisites

- An AlmaLinux/RHEL-family KVM host reachable as `pve-host` in `inventory.ini`,
  and AlmaLinux 10 cloud images/rollout as defined in `01-hypervisor.yml`.
- Root SSH keys for the inventory hosts. Paths use `~/.ssh/id_ed25519`; override
  `ansible_ssh_private_key_file` in `inventory.ini` if your key differs. The
  hypervisor playbook reads the public key from `~/.ssh/id_ed25519.pub`; override
  `ssh_pubkey_path` with `-e` when using another key.
- Built LatticeVE packages in `../LatticeVE/dist/packages` **or** a published
  GitHub Release (`LATTICEVE_PACKAGE_SOURCE=auto|local|release`, default `auto`,
  from `LATTICEVE_RELEASE_REPO=LatticeVE/LatticeVE`). When `auto` is set and
  local RPMs are absent in `../LatticeVE/dist/packages`, `02-latticeve.yml`
  downloads the RPMs for `latticeve_version` from GitHub Releases and verifies
  them against `SHA256SUMS`. To build locally from `../LatticeVE`:

  ```bash
  make VERSION=0.1.4 packages-all
  ```

  This builds the controller, agent, and Firecracker RPMs. The playbooks default
  to `latticeve_version: "0.2.3"` and `firecracker_version: "1.19.0"`; override
  them with `-e` if you build different versions. `nfpm` and the normal
  controller/agent build prerequisites are required (see the main repository).
  The lab playbooks disable GPG checking for these local RPMs.

- A Firecracker guest kernel. By default the compute playbook fetches the
  published K3s image catalog manifest
  (`k3s_image_manifest_url`, default:
  `https://github.com/LatticeVE/LatticeVE-k3s-images/releases/latest/download/index.json`),
  selects the image matching `k3s_version` (default `v1.37.4+k3s1`, override with
  `LATTICEVE_K3S_VERSION` or `-e k3s_version=...`), and installs the paired
  Firecracker kernel with SHA-256 verification. No local kernel build is needed.
  For offline or custom-kernel workflows, set
  `LATTICEVE_FIRECRACKER_KERNEL_LOCAL=/path/to/vmlinux` (or pass
  `-e firecracker_kernel_local=/path/...`) to install a local override. If the
  manifest is unreachable and no local kernel is provided, the playbook falls
  back to the stock Firecracker `vmlinux-6.1.155` and prints a warning because
  that kernel lacks the BTF/Cilium options needed for Cilium on Firecracker.

  The controller reads the same manifest URL from
  `LATTICEVE_K3S_IMAGE_MANIFEST_URL` and automatically registers official K3s
  image templates for published versions. Point that variable (or
  `k3s_image_manifest_url`) at an HTTPS mirror for air-gapped deployments, or
  set it to `off` to disable catalog sync.

## Running

Copy the example inventory and update `host_nic`, `host_mac`, and addresses in
`inventory.ini` and `01-hypervisor.yml` to match your environment:

```bash
cp inventory.ini.example inventory.ini
ansible-playbook 01-hypervisor.yml
ansible-playbook 02-latticeve.yml
```

`01-hypervisor.yml` provisions the three VMs and waits for SSH. `02-latticeve.yml`
installs and configures PostgreSQL, OVN Central, the LatticeVE controller (with
a local `admin` account via `latticeve create-admin`), NFS exports, compute host
packages, OVS/OVN, storage pools, zone/host bootstrap, and agent enrollment. It
waits for the controller `/readyz` endpoint before making bootstrap API calls.

To remove the VMs and their disks on the hypervisor:

```bash
ansible-playbook teardown.yml
```

The teardown refuses to delete a VM's disks if the VM is still running after
shutdown is requested.

## Verifying the lab

After `02-latticeve.yml` completes, check controller readiness, sign in to
`https://192.168.1.190:8443/` with `admin` and the generated password in
`/etc/latticeve/admin.pass` on `lve-ctrl`, create a personal `lve_ak_` API key
under **API Keys**, and optionally run the live E2E suite from `../LatticeVE`:

```bash
curl -sf --cacert /tmp/latticeve-dist/lab-ca.crt https://192.168.1.190:8443/readyz

LATTICEVE_E2E_CONFIRM=1 \
LATTICEVE_E2E_URL=https://192.168.1.190:8443 \
LATTICEVE_E2E_CA_FILE=/tmp/latticeve-dist/lab-ca.crt \
LATTICEVE_E2E_TOKEN="lve_ak_..." \
  ../LatticeVE/scripts/test-live-e2e.sh
```

## Notes

- Addresses and paths are intentionally lab defaults in `inventory.ini` and in
  the playbook `vars` (`ctrl_mgmt_ip`, `ctrl_lan_ip`, VM specs, and
  `latticeve_rpm_dir`). Adjust them consistently if your lab differs.
- Host enrollment tokens are only issued automatically for new hosts and for
  existing hosts whose controller state is still `discovered`. Existing enabled
  hosts with missing `/etc/latticeve/pki/agent.crt` or `agent.key` need their
  controller-side host state recovered before the playbook can re-enroll them.
- The Lab Root CA private key in `/etc/latticeve/pki` and `/etc/latticeve/admin.pass`
  are restricted to `root:root 0600`; the controller service reads only its runtime
  TLS and agent-CA material through group-readable files.
 - Compute hosts configure `ovn-bridge-mappings="physnet1:br-ex,external:br-ex"`
   so provider networks work with both the Setup Wizard default (`physnet1`) and
   legacy `external` mappings.

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
