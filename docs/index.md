---
icon: lucide/orbit
title: "Home"
description: "Virtual machines across many clusters, behind one Kubernetes-style API"
hide:
  - navigation
  - toc
---

<div class="ectobase-hero" markdown="1">
<div class="ectobase-hero__content" markdown="1">

# ectobase

Virtual machines across many clusters, behind one Kubernetes-style API. Central decides what should
exist. Each cell runs its machines on its own, also while central is away.

[Get started :material-arrow-right:](architecture.md){ .md-button .md-button--primary }
[How it works](architecture.md){ .md-button }

</div>
<div class="ectobase-hero__logo" markdown="1">

![An octopus in an astronaut's helmet, holding three connected cells](assets/logo.svg)

</div>
</div>

!!! warning "A prototype"

    ectobase runs end to end, and its end-to-end tests pass. Nobody runs it in production yet, and
    its APIs change without a migration path.

<div class="grid cards" markdown>

-   :lucide-server: __Operate it__

    ---

    Install central and the cells, add providers, and know what to do when a host or a cell is lost.

    [:octicons-arrow-right-24: Operate](deployment.md)

-   :lucide-puzzle: __Build a provider__

    ---

    ERI is the contract between ectobase and what runs machines, disks and networks.

    [:octicons-arrow-right-24: ERI](architecture.md)

</div>

```yaml
apiVersion: compute.ectobase.dev/v1alpha1
kind: Machine
metadata:
  name: web
```
