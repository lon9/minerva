# Converts `go doc -all` output into Markdown so the docs portal (which renders every body as
# Markdown) shows headings, fenced signatures and code blocks instead of a collapsed text blob.
# Used by scripts/generate-sdk-docs.sh.

function close_code() { if (in_code) { print "```"; print ""; in_code = 0 } pending_blank = 0 }
function close_decl() { if (in_decl) { print "```"; print ""; in_decl = 0 } }
function strip_comment(s) { sub(/\/\/.*$/, "", s); return s }
function count_depth(s,   t, o, c) {
  t = strip_comment(s)
  o = gsub(/[({]/, "&", t); c = gsub(/[)}]/, "&", t)
  return o - c
}
function decl_name(s,   n) {
  if (s ~ /^func \(/) {
    # func (c *Client) Method(...) -> Client.Method
    n = s; sub(/^func \([^ )]+ \*?/, "", n)
    recv = n; sub(/\).*/, "", recv)
    meth = n; sub(/^[^)]*\) /, "", meth); sub(/[(\[].*/, "", meth)
    return recv "." meth
  }
  n = s; sub(/^(func|type) /, "", n); sub(/[ (\[].*/, "", n)
  return n
}

NR == 1 && /^package / {
  path = $0; sub(/^[^"]*"/, "", path); sub(/".*/, "", path)
  print "# Package " $2; print ""
  print "```go"; print "import \"" path "\""; print "```"; print ""
  next
}

in_decl {
  if ($0 ~ /^    [^ ]/ && depth <= 0) { close_decl() }
  else if ($0 == "" && depth <= 0) { close_decl(); next }
  else { print; depth += count_depth($0); next }
}

/^[A-Z]+$/ {
  close_code()
  print "## " substr($0, 1, 1) tolower(substr($0, 2)); print ""
  next
}

/^(func|type|const|var)[ (]/ {
  close_code()
  if ($0 ~ /^(func|type) /) { print "### `" decl_name($0) "`"; print "" }
  print "```go"; print
  in_decl = 1; depth = count_depth($0)
  next
}

{
  line = $0
  if (line ~ /^    /) sub(/^    /, "", line)
  if (line ~ /^(\t|    )/) {
    if (!in_code) { print "```"; in_code = 1 }
    if (pending_blank) { print ""; pending_blank = 0 }
    sub(/^\t/, "", line)
    print line
    next
  }
  if (line == "") { if (in_code) pending_blank = 1; else print; next }
  close_code()
  print line
}

END { close_decl(); close_code() }
