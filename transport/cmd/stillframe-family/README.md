# stillframe-family

A small German web page on which one family sends photos to one Frameo frame. It
is separate from `stillframe-web`, which is for one person with several frames.

- One shared password, then "Wer bist du?" once per device. The names are not
  protected from each other: whoever has the password can pick any of them.
- Every person has their own pairing with the frame, so each photo arrives under
  its sender's name.
- One pairing, the `viewer`, shows the frame's photos to everybody. The owner has
  to approve viewing and managing on the frame for it.
- People can delete only photos sent under their own name here. The frame's list
  does not say who sent a photo, so the server picks each photo's id and notes it
  in `sent.json`. Photos sent before, or with the Frameo app, cannot be deleted.

```sh
stillframe-family -hash-password > password-hash   # type the password, then Enter
stillframe-family -host frame.example.com -family family.json \
  -password-hash password-hash -state /var/lib/stillframe-family -port 8790
```

`family.example.json` shows the list of people. `-state` holds the pairing keys:
keep it private, and never use a copy of it in two places at once. The server
listens on 127.0.0.1 only and needs a reverse proxy with HTTPS that sets
`X-Forwarded-For` itself.

`-socket PATH` listens on a unix socket instead of a port. To pair somebody without
the web page, run the same command as the same user with `-pair ID` and type the
friend code; the running server picks it up.

`-archive DIR` keeps a copy of everything on the frame: the original files, also of
videos and hidden photos, and for each an `ID.json` with its caption and dates. It
starts after a minute and looks for new ones every six hours, but only copies while
nobody has used the page for ten minutes. Files over 64 MB are left out and logged. Set
`GOMEMLIMIT`: a file takes several times its size in memory. Nothing is ever
removed from there, also not when somebody deletes a photo from the frame. Of a video,
the frame only hands out a still image. The page takes photos from this copy when it
can, and shows the gallery from it, with a notice, while the frame cannot be reached.

`-setup` adds the page `/einrichten`, where people are paired. Only start with it
while the site cannot be reached by strangers, or block `/einrichten`,
`/api/pairings/*` and `/api/access` in the proxy.
