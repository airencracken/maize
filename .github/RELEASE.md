# Publish the field guide

- Update the version, examples, and download links in `site/index.html`.
  Run the NVMe example against the kernel version shown on the page. Check the documented boot paths in disposable guests and keep the limits of those results visible.
- Test the interactive example with the keyboard and check the layout on mobile and desktop.
- After the release, run the Pages workflow from `master`.

```sh
gh workflow run pages.yml --ref master -R airencracken/maize
```

Open the [published guide](https://airencracken.github.io/maize/)
and verify its assets, release links, and links to the other three projects.
