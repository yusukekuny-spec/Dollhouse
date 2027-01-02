# Third-party parts of Saya

Saya itself is under the [GNU AGPL version 3](LICENSE). The parts below belong to others and keep their own licences. All of them may be distributed together with an AGPLv3 program.

## Inside the downloads

| Part | Licence | Where its text is |
| --- | --- | --- |
| [Caldera](https://github.com/yassinsolim/caldera), a separate program packed with Saya | MIT, © 2026 Jesús Gulfo | `LICENSE` and `THIRD_PARTY_LICENSES` in the archive that Saya carries and unpacks |
| [Hanken Grotesk](https://github.com/marcologous/hanken-grotesk), the font of the window | SIL Open Font License 1.1 | [FONT-LICENSE.txt](internal/saya/ui/FONT-LICENSE.txt) |
| [Go](https://go.dev), its runtime and standard library | BSD 3-Clause | Below |
| [AppImage runtime](https://github.com/AppImage/type2-runtime), only in the AppImage | MIT, with parts under other licences | Below |

## Downloaded during setup

These are separate programs and files that Saya fetches from their makers. They are not part of Saya, and Saya's licence does not apply to them.

- Basalt, Strata and llama.cpp are under the MIT licence.
- NVIDIA's CUDA libraries and AMD's ROCm libraries are under the terms of their makers.
- Each AI model has its own licence.

## Go

```text
Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

## AppImage runtime

```text
MIT License

Copyright (c) 2004-23 probonopd

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

The AppImage runtime executable contains statically linked code from
the following third party libraries, which are licensed under
the following terms:

* musl libc, licensed under the terms of
  https://git.musl-libc.org/cgit/musl/tree/COPYRIGHT
* libfuse, licensed under the terms of
  https://github.com/libfuse/libfuse/blob/master/LGPL2.txt
* squashfuse, licensed under the terms of
  https://github.com/vasi/squashfuse/blob/master/LICENSE
* libzstd, licensed under the terms of
  https://github.com/facebook/zstd/blob/dev/LICENSE
* zlib, licensed under the terms of
  https://zlib.net/zlib_license.html

```
