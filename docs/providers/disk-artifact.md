---
title: "OCI disk artifacts"
description: "The format of a disk image in a registry, and how a volume is filled from one"
---

# OCI disk artifacts

A Volume can be filled from a disk image in a container registry (`Volume.spec.source.image.reference`). This
page defines the format of that image. The first section is for whoever publishes one. The rest is the exact
specification, for whoever writes a storage provider.

It is ectobase's own format, and not KubeVirt's containerDisk. It is normative for every VolumeRuntime that
advertises `oci-disk` in its capability `eri.ectobase.dev/volume-sources`. A provider in Go need not
implement it: [`pkg/ocidisk`](https://github.com/ectobase/ectobase/tree/main/pkg/ocidisk) resolves and checks
an artifact and streams its disk, and `pkg/ocidisk/qcow2` inspects and converts an untrusted qcow2.

## Publish and use an image { #example }

1. Find the virtual size of the disk, in bytes: `qemu-img info --output=json disk.qcow2` shows it as
   `virtual-size`.

2. Push the disk with [oras](https://oras.land):

    ```sh
    oras push --artifact-type application/vnd.ectobase.disk.v1 \
      --annotation dev.ectobase.disk.virtual-size=10737418240 \
      registry.example.com/disks/ubuntu:24.04 \
      disk.qcow2:application/vnd.ectobase.disk.v1.qcow2
    ```

3. Name it in a Volume that is at least as large:

    ```yaml
    apiVersion: storage.ectobase.dev/v1alpha1
    kind: Volume
    metadata: {namespace: tenant-a, name: root}
    spec:
      volumeClassRef: {name: standard}
      size: 10Gi
      source:
        image:
          reference: registry.example.com/disks/ubuntu:24.04
          pullSecretRef: {name: regcred}   # a kubernetes.io/dockerconfigjson Secret
    ```

4. See how the import goes, in the Volume's phase and its condition `Ready`:

    | Phase | `Ready` | Meaning |
    |---|---|---|
    | `Provisioning` | `False/Importing` | the import runs |
    | `Available` | `True` | the disk is filled |
    | `Failed` | `False/SourceTooLarge` | the disk is larger than the Volume. Create a larger one, as this one stays `Failed` |
    | `Failed` | `False/SourcePullFailed` | the import failed. The message says why |
    | `Failed` | `False/SourceRejected` | the image is no acceptable disk: malformed, unsafe, or not as its annotations say |
    | not `Failed` | `False/SourceInvalid` | the pool does not import this kind of source. The provider tries again |
    | not `Failed` | `False/SourcePullFailed` | the pull Secret is missing, has no usable credentials, or the provider may not read it. The message names the Secret and what is wrong. The provider looks again at every resync |

    An import that has begun goes on without the Secret, unless the provider lost the right to read it. Then
    the Volume waits until it may again.

## The artifact { #artifact }

- **Manifest:** a standard OCI image manifest (`application/vnd.oci.image.manifest.v1+json`) with
  `artifactType: application/vnd.ectobase.disk.v1`.
- **Config:** the OCI empty descriptor (`application/vnd.oci.empty.v1+json`, digest
  `sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a`, size 2). An OCI image manifest
  must have a config; an artifact without one uses this descriptor, as `oras push` does.
- **Layers:** exactly one, the disk, with one of these media types:

    | Media type | Content |
    |---|---|
    | `application/vnd.ectobase.disk.v1.raw` | a raw disk image |
    | `application/vnd.ectobase.disk.v1.qcow2` | a qcow2 disk image |
    | `application/vnd.ectobase.disk.v1.raw+gzip` | a raw image, gzip-compressed |
    | `application/vnd.ectobase.disk.v1.raw+zstd` | a raw image, zstd-compressed |
    | `application/vnd.ectobase.disk.v1.qcow2+gzip` | a qcow2 image, gzip-compressed |
    | `application/vnd.ectobase.disk.v1.qcow2+zstd` | a qcow2 image, zstd-compressed |

- **Manifest annotations:**
    - `dev.ectobase.disk.virtual-size` (required): the size, in bytes as a decimal integer, of the disk the
      image expands to: a raw image's length, a qcow2 image's virtual size. It lets a backend check that the
      disk fits the Volume before it pulls the layer.
    - `org.opencontainers.image.title` (optional): a human-readable name.

The command above pushes this manifest:

```json
{
  "schemaVersion": 2,
  "mediaType": "application/vnd.oci.image.manifest.v1+json",
  "artifactType": "application/vnd.ectobase.disk.v1",
  "config": {
    "mediaType": "application/vnd.oci.empty.v1+json",
    "digest": "sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a",
    "size": 2
  },
  "layers": [{
    "mediaType": "application/vnd.ectobase.disk.v1.qcow2",
    "digest": "sha256:…",
    "size": 734003200,
    "annotations": {"org.opencontainers.image.title": "disk.qcow2"}
  }],
  "annotations": {"dev.ectobase.disk.virtual-size": "10737418240"}
}
```

### A reference to an index

A reference may resolve to an OCI image index. The backend then uses the one manifest in it whose artifact type
is `application/vnd.ectobase.disk.v1`, and fails the import if there is none or more than one. A manifest's
artifact type is the `artifactType` of its descriptor in the index when the descriptor has one; otherwise the
backend fetches the manifest and reads its own `artifactType`.

Platforms are not looked at: a Volume is imported before any machine uses it, so the backend has no
architecture to choose by. Multi-arch disk indexes are therefore unsupported. Publish one disk per
architecture under its own reference.

## The import { #import }

A backend that imports the artifact into a volume of `size_bytes`:

1. resolves the reference (`OCIImage.reference`), with `OCIImage.registry_auth` when set. `OCIImage.digest`,
   when set, pins what the reference resolves to: the manifest, or the index when the reference is an index,
   from which the manifest is then chosen as above.
2. checks the artifact type, that there is exactly one layer, and its media type. A violation is
   `VOLUME_STATE_FAILED` with a message.
3. checks `dev.ectobase.disk.virtual-size` ≤ `size_bytes`. A larger disk is `InvalidArgument` with reason
   `SOURCE_TOO_LARGE` from `CreateVolume`, or `VOLUME_STATE_FAILED` with `VolumeInfo.reason`
   `SOURCE_TOO_LARGE` when it is found out during the import. A missing or unparsable annotation is
   `VOLUME_STATE_FAILED`.
4. pulls the layer, decompressing it as it streams, and writes the disk to the start of the volume. Bytes past
   the disk read as zero.
5. reports `VOLUME_STATE_READY`, or `VOLUME_STATE_FAILED` with a message.

**Repeated calls.** `CreateVolume` is asynchronous and idempotent (ERI `volumeruntime.proto`): the first call
answers `VOLUME_STATE_PROVISIONING`, and later calls with the same volume, size and source (`reference` and
`digest`; credentials may differ) answer the current state.

**Docker Hub.** `OCIImage.reference` is normalized, so a Docker Hub image is named with the registry
`docker.io` (`docker.io/library/ubuntu:24.04`). That is not the host of Docker Hub's registry API, which is
`registry-1.docker.io`. oras-go v2.7.1 maps it (`registry.Reference.Host`); a backend that pulls with another
client must map `docker.io` to `registry-1.docker.io` itself. The volumeprovider looks up the credentials for
`docker.io`, and takes a pull Secret's `index.docker.io` and `registry-1.docker.io` keys (with or without a
scheme and path) as `docker.io`.
