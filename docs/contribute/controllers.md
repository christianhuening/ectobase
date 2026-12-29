---
title: "Read objects in a controller"
description: "How a controller reads what it needs without loading more, and when it must not trust its cache"
---

# Read objects in a controller

A List that reads every object is cheap in a test and expensive in a large installation. This page has the
rules for reads in core's controllers. Read it before you add a Get or a List to one, or review one.

A controller reads from two places:

- **Its cache**, which watches fill. A read costs the API server nothing, but may show an older state.
- **Past the cache** (`APIReader`). A read shows what is stored now.

## Which read to use

Take the first of these that fits:

1. **You know the name: Get.** Many names can be derived. The objects of a run are named after the Machine and
   its epoch, and a report after its host and provider. For the exception on an active assignment with
   many disks, see [reads past the cache](#reads-past-the-cache).
2. **You want what belongs to something: List from the cache with an index.** A label selector gives the same
   objects, but looks at every object of the kind. The indexes that several controllers use are in
   [`internal/index`](https://github.com/ectobase/ectobase/blob/main/internal/index/index.go), those of one
   controller next to it. This is also how an event handler finds the objects to reconcile.
3. **You want every object: List from the cache with `client.UnsafeDisableDeepCopy`**, if you only count or add
   up. The objects are the cache's own, and must not be changed. Without the option, each is copied.
4. **You have to prove that nothing is left, or that nothing was missed**, right before a decision that
   depends on it: List past the cache. Select by label what you ask for, if every such object has the label. An
   index of the cache does not work here. The API server refuses it, except for the few fields that a kind
   declares as selectable, like a Volume's holder.

A List with no index and no selector needs a reason: it means every object, or there are only a few, like
cells, pools and classes.

## Reads past the cache

- **They can wait long.** The API server answers a List only once its own cache has caught up with the last
  write. While much is written this takes far longer than a Get. A selector makes the answer shorter, not the
  wait.
- **Some have a fixed order.** An entry of a record is written before its grant, for example, so the grants are
  read before the record. A comment says so where it matters. Do not change such an order, or replace one of
  its reads by the cache.
- **Ask the cache first whether there is anything to do.** That is safe if whatever changes the answer also
  brings the next pass.

`Records` has one exception to getting each object by name. When the cache shows at least 16 volume
grants of an active assignment, the controller can [read them together](../how-it-works/scale.md)
past the cache. It selects by namespace, Machine UID and epoch, checks the assignment UID on each
grant and uses only the names it would have asked for. A missing label can hide a grant, so it
still gets each name the List missed. A failed read ends the pass. The grants still come before
the record.
