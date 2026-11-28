# Open questions

Points that could not be decided from the requirements. Each has the current
behaviour, so nothing is blocked. Earlier answers are recorded in the
[decisions](docs/technical/decisions.md).

## 1. Is the age of an image the right measure for deleting it?

Docker only knows when an image was built, not when it was last used.

**Now:** after a sync, unused images built more than `image_cleanup_after` (7
days) ago are deleted. A replaced image of an old build goes at the next cleanup,
within an hour. **Option:** Branchverse remembers since when each image is unused
and deletes it that long afterwards.

Answer:

## 2. Which access control sits in front of Branchverse?

Whatever it stores in cookies for the whole domain reaches the code of previews.

**Now:** only the session cookie and header of Cloudflare Access are removed, which
is the one part of the code that is specific to a product. **Option:** a setting
listing the cookies and headers to remove.

Answer:
