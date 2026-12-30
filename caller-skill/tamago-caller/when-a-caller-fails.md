# When a caller fails

Look in this order, and stop at the first thing that is wrong. Mend that, run the caller again, and start from the top. Done when the call that failed gets its payload and the code agrees with every point below that touches it.

To look, log for each request its method, address, header names, field names, the length of each value, and the answer's status and body. Mask the API key, the cookies and the script.

1. **Did Tamago answer?** Its answers are JSON. With no answer, or a page of something in between, look at the address, the network and the proxy settings. Do not mend this with a second try: Tamago may have counted the payload.
2. **Which `code`?** Do what its row in [Failures](SKILL.md#failures) says. `message` often names the field.
3. **Is the request right?** Compare method, path, headers and field names with [The addresses](SKILL.md#the-addresses). The usual faults:
   - a field of another protection's address, or one that belongs to another request of the visit
   - `content-encoding` that does not name how the body was squeezed, or is there twice
4. **`send_the_whole_script` each time for the same script?** (sensor and reese84) The hash is not the script's. Compare it with the `script_hash` in the answer to the request that held `script`. When they differ, the program changed the text before hashing it: trimmed it, changed its line ends, or decoded it with the wrong letters.
5. **`busy` that never ends?** After `busy` without `Retry-After`, or with 0, the next request must hold `script` again if the one before did. After `busy` with more than 0, the wait must be as long as the header says.
6. **Nothing found on the page?** Fetch the page-parsing rules again and apply them by hand to the page the caller got. A page without the script can be an error page of the site, or one without this protection.
7. **A payload came, and the site does not take it?** Go through "When a visit fails" in the protection's file: [sensor](sensor.md#when-a-visit-fails), [reese84](reese84.md#when-a-visit-fails) or [utmvc](utmvc.md#when-a-visit-fails).
8. **It works, but slowly?** Look for a new connection for each call, a whole script sent first, a body that is not squeezed, or a visit that waits for the rules. [One connection](SKILL.md#one-connection) and [The fast way](SKILL.md#the-fast-way) say what is right.
