# SPDX-FileCopyrightText: The Docling Contributors
# SPDX-License-Identifier: MIT

"""Office Math Markup Language (OMML) to LaTeX converter.

Adapted from Docling (docling/backend/docx/latex/omml.py and latex_dict.py,
MIT License), which itself was adapted from
https://github.com/xiilei/dwml/blob/master/dwml/omml.py.

Includes a pure-Python fallback Unicode-to-LaTeX encoder when ``pylatexenc`` is
not installed, so agronomic Word documents with OMML formulas convert cleanly
without optional third-party dependencies.
"""

from __future__ import annotations

import logging
from typing import Any, Final, Iterator

import lxml.etree as ET
from lxml.etree import _Element

from docreader.parser.symbol_fonts import normalize_symbol_pua_text

try:  # pragma: no cover - optional acceleration
    from pylatexenc.latexencode import UnicodeToLatexEncoder as _PyLatexEncoder
except ImportError:
    _PyLatexEncoder = None

OMML_NS: Final[str] = "{http://schemas.openxmlformats.org/officeDocument/2006/math}"

_log = logging.getLogger(__name__)

# --- LaTeX dictionary constants (MIT, Docling / dwml) -----------------------

CHARS: Final[tuple[str, ...]] = ("{", "}", "_", "^", "#", "&", "$", "%", "~")
BLANK: Final[str] = ""
BACKSLASH: Final[str] = "\\"
ALN: Final[str] = "&"

MATH_CHARS: Final[tuple[str, ...]] = (
    BACKSLASH,
    "<",
    ">",
    "=",
    "+",
    "*",
    "/",
    "^",
    "_",
    "{",
    "}",
)

CHR: Final[dict[str, str]] = {
    "\u0300": "\\grave{%s}",
    "\u0301": "\\acute{%s}",
    "\u0302": "\\hat{%s}",
    "\u0303": "\\tilde{%s}",
    "\u0304": "\\bar{%s}",
    "\u0305": "\\overbar{%s}",
    "\u0306": "\\breve{%s}",
    "\u0307": "\\dot{%s}",
    "\u0308": "\\ddot{%s}",
    "\u0309": "\\ovhook{%s}",
    "\u030a": "\\ocirc{%s}",
    "\u030c": "\\check{%s}",
    "\u0310": "\\candra{%s}",
    "\u0312": "\\oturnedcomma{%s}",
    "\u0315": "\\ocommatopright{%s}",
    "\u031a": "\\droang{%s}",
    "\u0338": "\\not{%s}",
    "\u20d0": "\\leftharpoonaccent{%s}",
    "\u20d1": "\\rightharpoonaccent{%s}",
    "\u20d2": "\\vertoverlay{%s}",
    "\u20d6": "\\overleftarrow{%s}",
    "\u20d7": "\\vec{%s}",
    "\u20db": "\\dddot{%s}",
    "\u20dc": "\\ddddot{%s}",
    "\u20e1": "\\overleftrightarrow{%s}",
    "\u20e7": "\\annuity{%s}",
    "\u20e9": "\\widebridgeabove{%s}",
    "\u20f0": "\\asteraccent{%s}",
    "\u0330": "\\wideutilde{%s}",
    "\u0331": "\\underbar{%s}",
    "\u20e8": "\\threeunderdot{%s}",
    "\u20ec": "\\underrightharpoondown{%s}",
    "\u20ed": "\\underleftharpoondown{%s}",
    "\u20ee": "\\underledtarrow{%s}",
    "\u20ef": "\\underrightarrow{%s}",
    "\u23b4": "\\overbracket{%s}",
    "\u23dc": "\\overparen{%s}",
    "\u23de": "\\overbrace{%s}",
    "\u23b5": "\\underbracket{%s}",
    "\u23dd": "\\underparen{%s}",
    "\u23df": "\\underbrace{%s}",
}

CHR_BO: Final[dict[str, str]] = {
    "\u2140": "\\Bbbsum",
    "\u220f": "\\prod",
    "\u2210": "\\coprod",
    "\u2211": "\\sum",
    "\u222b": "\\int",
    "\u222c": "\\iint",
    "\u222d": "\\iiint",
    "\u222e": "\\oint",
    "\u222f": "\\oiint",
    "\u2230": "\\oiiint",
    "\u22c0": "\\bigwedge",
    "\u22c1": "\\bigvee",
    "\u22c2": "\\bigcap",
    "\u22c3": "\\bigcup",
    "\u2a00": "\\bigodot",
    "\u2a01": "\\bigoplus",
    "\u2a02": "\\bigotimes",
}

T: Final[dict[str, str]] = {
    # Mathematical italic Greek letters
    "\U0001d6fc": "\\alpha ",
    "\U0001d6fd": "\\beta ",
    "\U0001d6fe": "\\gamma ",
    "\U0001d6ff": "\\delta ",
    "\U0001d700": "\\epsilon ",
    "\U0001d701": "\\zeta ",
    "\U0001d702": "\\eta ",
    "\U0001d703": "\\theta ",
    "\U0001d704": "\\iota ",
    "\U0001d705": "\\kappa ",
    "\U0001d706": "\\lambda ",
    "\U0001d707": "\\mu ",
    "\U0001d708": "\\nu ",
    "\U0001d709": "\\xi ",
    "\U0001d70a": "\\omicron ",
    "\U0001d70b": "\\pi ",
    "\U0001d70c": "\\rho ",
    "\U0001d70d": "\\varsigma ",
    "\U0001d70e": "\\sigma ",
    "\U0001d70f": "\\tau ",
    "\U0001d710": "\\upsilon ",
    "\U0001d711": "\\phi ",
    "\U0001d712": "\\chi ",
    "\U0001d713": "\\psi ",
    "\U0001d714": "\\omega ",
    "\U0001d715": "\\partial ",
    "\U0001d716": "\\varepsilon ",
    "\U0001d717": "\\vartheta ",
    "\U0001d718": "\\varkappa ",
    "\U0001d719": "\\varphi ",
    "\U0001d71a": "\\varrho ",
    "\U0001d71b": "\\varpi ",
    # Standard Greek letters (common in OMML runs)
    "\u0391": "A",
    "\u0392": "B",
    "\u0393": "\\Gamma ",
    "\u0394": "\\Delta ",
    "\u0398": "\\Theta ",
    "\u039b": "\\Lambda ",
    "\u039e": "\\Xi ",
    "\u03a0": "\\Pi ",
    "\u03a3": "\\Sigma ",
    "\u03a6": "\\Phi ",
    "\u03a8": "\\Psi ",
    "\u03a9": "\\Omega ",
    "\u03b1": "\\alpha ",
    "\u03b2": "\\beta ",
    "\u03b3": "\\gamma ",
    "\u03b4": "\\delta ",
    "\u03b5": "\\epsilon ",
    "\u03b6": "\\zeta ",
    "\u03b7": "\\eta ",
    "\u03b8": "\\theta ",
    "\u03b9": "\\iota ",
    "\u03ba": "\\kappa ",
    "\u03bb": "\\lambda ",
    "\u03bc": "\\mu ",
    "\u03bd": "\\nu ",
    "\u03be": "\\xi ",
    "\u03c0": "\\pi ",
    "\u03c1": "\\rho ",
    "\u03c3": "\\sigma ",
    "\u03c4": "\\tau ",
    "\u03c5": "\\upsilon ",
    "\u03c6": "\\phi ",
    "\u03c7": "\\chi ",
    "\u03c8": "\\psi ",
    "\u03c9": "\\omega ",
    # Relation and operator symbols
    "\u2190": "\\leftarrow ",
    "\u2191": "\\uparrow ",
    "\u2192": "\\rightarrow ",
    "\u2193": "\\downarrow ",
    "\u2194": "\\leftrightarrow ",
    "\u2195": "\\updownarrow ",
    "\u2196": "\\nwarrow ",
    "\u2197": "\\nearrow ",
    "\u2198": "\\searrow ",
    "\u2199": "\\swarrow ",
    "\u22ee": "\\vdots ",
    "\u22ef": "\\cdots ",
    "\u22f0": "\\adots ",
    "\u22f1": "\\ddots ",
    "\u2260": "\\ne ",
    "\u2264": "\\leq ",
    "\u2265": "\\geq ",
    "\u2266": "\\leqq ",
    "\u2267": "\\geqq ",
    "\u2268": "\\lneqq ",
    "\u2269": "\\gneqq ",
    "\u226a": "\\ll ",
    "\u226b": "\\gg ",
    "\u2248": "\\approx ",
    "\u2261": "\\equiv ",
    "\u2208": "\\in ",
    "\u2209": "\\notin ",
    "\u220b": "\\ni ",
    "\u220c": "\\nni ",
    "\u221e": "\\infty ",
    "\u00b0": "^\\circ ",
    "\u00b1": "\\pm ",
    "\u00f7": "\\div ",
    "\u2213": "\\mp ",
    "\u22c5": "\\cdot ",
    "\u221a": "\\sqrt ",
    "\u2202": "\\partial ",
    "\u2207": "\\nabla ",
    # Mathematical italic Latin uppercase & lowercase
    "\U0001d434": "A",
    "\U0001d435": "B",
    "\U0001d436": "C",
    "\U0001d437": "D",
    "\U0001d438": "E",
    "\U0001d439": "F",
    "\U0001d43a": "G",
    "\U0001d43b": "H",
    "\U0001d43c": "I",
    "\U0001d43d": "J",
    "\U0001d43e": "K",
    "\U0001d43f": "L",
    "\U0001d440": "M",
    "\U0001d441": "N",
    "\U0001d442": "O",
    "\U0001d443": "P",
    "\U0001d444": "Q",
    "\U0001d445": "R",
    "\U0001d446": "S",
    "\U0001d447": "T",
    "\U0001d448": "U",
    "\U0001d449": "V",
    "\U0001d44a": "W",
    "\U0001d44b": "X",
    "\U0001d44c": "Y",
    "\U0001d44d": "Z",
    "\U0001d44e": "a",
    "\U0001d44f": "b",
    "\U0001d450": "c",
    "\U0001d451": "d",
    "\U0001d452": "e",
    "\U0001d453": "f",
    "\U0001d454": "g",
    "\U0001d456": "i",
    "\U0001d457": "j",
    "\U0001d458": "k",
    "\U0001d459": "l",
    "\U0001d45a": "m",
    "\U0001d45b": "n",
    "\U0001d45c": "o",
    "\U0001d45d": "p",
    "\U0001d45e": "q",
    "\U0001d45f": "r",
    "\U0001d460": "s",
    "\U0001d461": "t",
    "\U0001d462": "u",
    "\U0001d463": "v",
    "\U0001d464": "w",
    "\U0001d465": "x",
    "\U0001d466": "y",
    "\U0001d467": "z",
}

FUNC: Final[dict[str, str]] = {
    "sin": "\\sin({fe})",
    "cos": "\\cos({fe})",
    "tan": "\\tan({fe})",
    "arcsin": "\\arcsin({fe})",
    "arccos": "\\arccos({fe})",
    "arctan": "\\arctan({fe})",
    "arccot": "\\arccot({fe})",
    "sinh": "\\sinh({fe})",
    "cosh": "\\cosh({fe})",
    "tanh": "\\tanh({fe})",
    "coth": "\\coth({fe})",
    "sec": "\\sec({fe})",
    "csc": "\\csc({fe})",
    "mod": "\\mod {fe}",
    "max": "\\max({fe})",
    "min": "\\min({fe})",
    "log": "\\log({fe})",
    "ln": "\\ln({fe})",
    "exp": "\\exp({fe})",
    "det": "\\det({fe})",
    "gcd": "\\gcd({fe})",
    "deg": "\\deg({fe})",
    "hom": "\\hom({fe})",
    "ker": "\\ker({fe})",
    "dim": "\\dim({fe})",
    "arg": "\\arg({fe})",
    "inf": "\\inf({fe})",
    "sup": "\\sup({fe})",
    "lim": "\\lim({fe})",
    "Pr": "\\Pr({fe})",
}

FUNC_PLACE: Final[str] = "{fe}"
BRK: Final[str] = "\\\\"

CHR_DEFAULT: Final[dict[str, str]] = {
    "ACC_VAL": "\\hat{%s}",
    "GROUPCHR_VAL": "\\underbrace{%s}",
}

GROUPING_FUNCS: Final[tuple[str, ...]] = (
    "\\underbrace",
    "\\overbrace",
    "\\underparen",
    "\\overparen",
    "\\underbracket",
    "\\overbracket",
)

POS: Final[dict[str, str]] = {
    "top": "\\overline{%s}",
    "bot": "\\underline{%s}",
}

POS_DEFAULT: Final[dict[str, str]] = {
    "BAR_VAL": "\\overline{%s}",
}

SUB: Final[str] = "_{%s}"
SUP: Final[str] = "^{%s}"

F: Final[dict[str, str]] = {
    "bar": "\\frac{%(num)s}{%(den)s}",
    "skw": r"^{%(num)s}/_{%(den)s}",
    "noBar": "\\genfrac{}{}{0pt}{}{%(num)s}{%(den)s}",
    "lin": "{%(num)s}/{%(den)s}",
}
F_DEFAULT: Final[str] = "\\frac{%(num)s}{%(den)s}"
D: Final[str] = "\\left%(left)s%(text)s\\right%(right)s"
D_DEFAULT: Final[dict[str, str]] = {"left": "(", "right": ")", "null": "."}
RAD: Final[str] = "\\sqrt[%(deg)s]{%(text)s}"
RAD_DEFAULT: Final[str] = "\\sqrt{%(text)s}"
ARR: Final[str] = "%(text)s"

LIM_FUNC: Final[dict[str, str]] = {
    "lim": "\\lim_{%(lim)s}",
    "max": "\\max_{%(lim)s}",
    "min": "\\min_{%(lim)s}",
    "argmax": "\\operatorname{argmax}_{%(lim)s}",
    "argmin": "\\operatorname{argmin}_{%(lim)s}",
}

LIM_TO: Final[tuple[str, str]] = ("\\rightarrow", "\\to")
LIM_UPP: Final[str] = "\\overset{%(lim)s}{%(text)s}"
M: Final[str] = "\\begin{matrix}%(text)s\\end{matrix}"


class _FallbackUnicodeToLatexEncoder:
    """Zero-dependency Unicode-to-LaTeX fallback used when pylatexenc is absent."""

    def unicode_to_latex(self, s: str) -> str:
        if s in T:
            return T[s]
        if s in CHR_BO:
            return CHR_BO[s] + " "
        return s


def _make_unicode_encoder() -> Any:
    if _PyLatexEncoder is not None:
        return _PyLatexEncoder(
            replacement_latex_protection="braces-all",
            unknown_char_policy="keep",
            unknown_char_warning=False,
        )
    return _FallbackUnicodeToLatexEncoder()


def escape_latex(strs: str) -> str:
    """Escape special LaTeX characters in a string."""
    last = None
    new_chr = []
    strs = strs.replace(r"\\", "\\")
    for c in strs:
        if (c in CHARS) and (last != BACKSLASH):
            new_chr.append(BACKSLASH + c)
        else:
            new_chr.append(c)
        last = c
    return BLANK.join(new_chr)


def get_val(key: str | None, default: str, store: dict | None = CHR) -> str:
    if key is not None:
        return key if not store else store.get(key, key)
    return default


class Tag2Method:
    """Base class for processing XML elements by mapping OMML tags to methods."""

    tag2meth: dict[str, Any] = {}

    def call_method(self, elm: _Element, stag: str | None = None) -> Any | None:
        getmethod = self.tag2meth.get
        if stag is None:
            stag = elm.tag.replace(OMML_NS, "")
        method = getmethod(stag)
        if method:
            return method(self, elm)
        return None

    def process_children_list(
        self, elm: _Element, include: tuple[str, ...] | None = None
    ) -> Iterator[tuple[str, Any, _Element]]:
        for _e in list(elm):
            if not isinstance(_e.tag, str) or OMML_NS not in _e.tag:
                continue
            stag = _e.tag.replace(OMML_NS, "")
            if include and (stag not in include):
                continue
            t = self.call_method(_e, stag=stag)
            if t is None:
                t = self.process_unknow(_e, stag)
                if t is None:
                    continue
            yield (stag, t, _e)

    def process_children_dict(
        self, elm: _Element, include: tuple[str, ...] | None = None
    ) -> dict[str, Any]:
        latex_chars: dict[str, Any] = {}
        for stag, t, _e in self.process_children_list(elm, include):
            latex_chars[stag] = t
        return latex_chars

    def process_children(
        self, elm: _Element, include: tuple[str, ...] | None = None
    ) -> str:
        return BLANK.join(
            t if not isinstance(t, Tag2Method) else str(t)
            for _stag, t, _e in self.process_children_list(elm, include)
        )

    def process_unknow(self, elm: _Element, stag: str) -> Any | None:
        return None


class Pr(Tag2Method):
    """Properties element processor for OMML elements."""

    text: str
    __val_tags: tuple[str, ...]
    __innerdict: dict[str, Any]

    def __init__(self, elm: _Element):
        self.__val_tags = ("chr", "pos", "begChr", "endChr", "type")
        self.__innerdict = {}
        self.text = self.process_children(elm)

    def __str__(self) -> str:
        return self.text

    def __getattr__(self, name: str) -> Any | None:
        return self.__innerdict.get(name, None)

    def do_brk(self, elm: _Element) -> str:
        self.__innerdict["brk"] = BRK
        return BRK

    def do_common(self, elm: _Element) -> None:
        stag = elm.tag.replace(OMML_NS, "")
        if stag in self.__val_tags:
            t = elm.get(f"{OMML_NS}val")
            self.__innerdict[stag] = t
        return None

    tag2meth = {
        "brk": do_brk,
        "chr": do_common,
        "pos": do_common,
        "begChr": do_common,
        "endChr": do_common,
        "type": do_common,
    }


class oMath2Latex(Tag2Method):
    """Convert OMML oMath elements to LaTeX format."""

    _t_dict: dict[str, str] = T
    __direct_tags: tuple[str, ...] = ("box", "num", "den", "deg", "e")

    def __init__(self, element: _Element):
        self.u = _make_unicode_encoder()
        self._latex = self.process_children(element)

    def __str__(self) -> str:
        return " ".join(self.latex.split())

    def process_unknow(self, elm: _Element, stag: str) -> Any | None:
        if stag in self.__direct_tags:
            return self.process_children(elm)
        if stag[-2:] == "Pr":
            return Pr(elm)
        return None

    @staticmethod
    def _get_properties(c_dict: dict[str, Any], stag: str) -> Pr:
        pr = c_dict.get(stag)
        return pr if pr is not None else Pr(ET.Element(stag))

    @property
    def latex(self) -> str:
        return self._latex

    @staticmethod
    def _get_template(key: str | None, default: str, store: dict[str, str]) -> str:
        if key is not None:
            return store.get(key, default)
        return default

    def do_acc(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm)
        latex_s = self._get_template(
            self._get_properties(c_dict, "accPr").chr,
            default=CHR_DEFAULT["ACC_VAL"],
            store=CHR,
        )
        if "%s" in latex_s:
            return latex_s % (c_dict.get("e", ""),)
        return latex_s

    def do_bar(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm)
        pr = self._get_properties(c_dict, "barPr")
        latex_s = self._get_template(pr.pos, default=POS_DEFAULT["BAR_VAL"], store=POS)
        if "%s" in latex_s:
            return pr.text + (latex_s % (c_dict.get("e", ""),))
        return pr.text + latex_s

    def do_d(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm)
        pr = self._get_properties(c_dict, "dPr")
        null = D_DEFAULT["null"]
        s_val = get_val(pr.begChr, default=D_DEFAULT["left"], store=T)
        e_val = get_val(pr.endChr, default=D_DEFAULT["right"], store=T)
        return pr.text + (
            D
            % {
                "left": null if not s_val else escape_latex(s_val),
                "text": c_dict.get("e", ""),
                "right": null if not e_val else escape_latex(e_val),
            }
        )

    def do_spre(self, elm: _Element) -> None:
        _log.warning("pre-sub-superscript element not supported yet")
        return None

    @staticmethod
    def _needs_grouping(latex_str: str) -> bool:
        return "\\frac" in latex_str or "\\sqrt" in latex_str

    @staticmethod
    def _unwrap_script(script: str, marker: str) -> str:
        prefix = f"{marker}{{"
        if script.startswith(prefix) and script.endswith("}"):
            return script[len(prefix) : -1]
        return script

    def do_ssub(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm, include=("e", "sub", "sSubPr"))
        base = c_dict.get("e", "").rstrip()
        sub = self._unwrap_script(c_dict.get("sub", ""), "_")
        if self._needs_grouping(base):
            base = "{" + base + "}"
        return base + (SUB % sub)

    def do_ssup(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm, include=("e", "sup", "sSupPr"))
        base = c_dict.get("e", "").rstrip()
        sup = self._unwrap_script(c_dict.get("sup", ""), "^")
        if self._needs_grouping(base):
            base = "{" + base + "}"
        return base + (SUP % sup)

    def do_ssubsup(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(
            elm, include=("e", "sub", "sup", "sSubSupPr")
        )
        base = c_dict.get("e", "").rstrip()
        sub = self._unwrap_script(c_dict.get("sub", ""), "_")
        sup = self._unwrap_script(c_dict.get("sup", ""), "^")
        if self._needs_grouping(base):
            base = "{" + base + "}"
        return base + (SUB % sub) + (SUP % sup)

    def do_sub(self, elm: _Element) -> str:
        return SUB % self.process_children(elm)

    def do_sup(self, elm: _Element) -> str:
        return SUP % self.process_children(elm)

    def do_f(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm)
        pr = c_dict.get("fPr")
        if pr is None:
            return F_DEFAULT % {
                "num": c_dict.get("num", ""),
                "den": c_dict.get("den", ""),
            }
        latex_s = self._get_template(pr.type, default=F_DEFAULT, store=F)
        return pr.text + (
            latex_s % {"num": c_dict.get("num", ""), "den": c_dict.get("den", "")}
        )

    def do_func(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm)
        func_name = c_dict.get("fName", "")
        return func_name.replace(FUNC_PLACE, c_dict.get("e", ""))

    def do_fname(self, elm: _Element) -> str:
        latex_chars = []
        for stag, t, _e in self.process_children_list(elm):
            if stag == "r":
                if FUNC.get(t):
                    latex_chars.append(FUNC[t])
                elif isinstance(t, str):
                    latex_chars.append(t)
            elif isinstance(t, str):
                latex_chars.append(t)
        t_joined = BLANK.join(latex_chars)
        return t_joined if FUNC_PLACE in t_joined else t_joined + FUNC_PLACE

    def do_groupchr(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm)
        pr = self._get_properties(c_dict, "groupChrPr")
        latex_s = self._get_template(
            pr.chr, default=CHR_DEFAULT["GROUPCHR_VAL"], store=CHR
        )
        if "%s" in latex_s:
            return pr.text + (latex_s % (c_dict.get("e", ""),))
        return pr.text + latex_s

    def do_rad(self, elm: _Element) -> str:
        c_dict = self.process_children_dict(elm)
        text = c_dict.get("e", "")
        deg_text = c_dict.get("deg")
        if deg_text:
            return RAD % {"deg": deg_text, "text": text}
        return RAD_DEFAULT % {"text": text}

    def do_eqarr(self, elm: _Element) -> str:
        return ARR % {
            "text": BRK.join(
                t for _stag, t, _e in self.process_children_list(elm, include=("e",))
            )
        }

    def do_limlow(self, elm: _Element) -> str:
        t_dict = self.process_children_dict(elm, include=("e", "lim"))
        base = t_dict.get("e", "")
        lim = t_dict.get("lim", "")
        latex_s = LIM_FUNC.get(base)
        if latex_s:
            return latex_s % {"lim": lim}
        if any(base.startswith(f"{func}{{") for func in GROUPING_FUNCS):
            return f"{base}_{{{lim}}}"
        return f"{base}_{{{lim}}}"

    def do_limupp(self, elm: _Element) -> str:
        t_dict = self.process_children_dict(elm, include=("e", "lim"))
        return LIM_UPP % {"lim": t_dict.get("lim", ""), "text": t_dict.get("e", "")}

    def do_lim(self, elm: _Element) -> str:
        result = self.process_children(elm).replace(LIM_TO[0], LIM_TO[1]).rstrip()
        if result.endswith(BACKSLASH + BACKSLASH):
            result = result[:-2].rstrip()
        if result and not any(char in result for char in MATH_CHARS):
            result = result.replace(" ", BACKSLASH + " ")
        return result

    def do_m(self, elm: _Element) -> str:
        rows = []
        for stag, t, _e in self.process_children_list(elm):
            if stag == "mr":
                rows.append(t)
        return M % {"text": BRK.join(rows)}

    def do_mr(self, elm: _Element) -> str:
        return ALN.join(
            t for _stag, t, _e in self.process_children_list(elm, include=("e",))
        )

    def do_nary(self, elm: _Element) -> str:
        res = []
        bo = "\\int"
        for stag, t, _e in self.process_children_list(elm):
            if stag == "naryPr":
                bo = get_val(t.chr, default="\\int", store=CHR_BO)
            else:
                res.append(t)
        return bo + BLANK.join(res)

    _MATH_CHAR_MAP: dict[str, str] = {
        "\u2013": "-",
        "\u2014": "-",
        "\u2212": "-",
        "\u005e": "^",
        "\u00d7": "\\times ",
    }

    def process_unicode(self, s: str) -> str:
        if s in self._MATH_CHAR_MAP:
            return self._MATH_CHAR_MAP[s]

        out_latex_str = self.u.unicode_to_latex(s)
        if (
            not s.startswith("{")
            and out_latex_str.startswith("{")
            and not s.endswith("}")
            and out_latex_str.endswith("}")
        ):
            out_latex_str = f" {out_latex_str[1:-1]} "
        if "ensuremath" in out_latex_str:
            out_latex_str = out_latex_str.replace("\\ensuremath{", " ").replace("}", " ")
        if out_latex_str.strip().startswith("\\text"):
            out_latex_str = f" \\text{{{out_latex_str}}} "
        return out_latex_str

    def do_r(self, elm: _Element) -> str:
        _str = []
        _base_str = []
        found_text = elm.findtext(f"./{OMML_NS}t")
        if found_text:
            # Normalize any embedded Word Symbol PUA glyphs before LaTeX encoding.
            found_text = normalize_symbol_pua_text(found_text)
            for s in found_text:
                _str.append(self.process_unicode(s))
                _base_str.append(s)

        proc_str = escape_latex(BLANK.join(_str))
        base_proc_str = BLANK.join(_base_str)

        if "{" not in base_proc_str and "\\{" in proc_str:
            proc_str = proc_str.replace("\\{", "{")
        if "}" not in base_proc_str and "\\}" in proc_str:
            proc_str = proc_str.replace("\\}", "}")

        for orig, mapped in self._MATH_CHAR_MAP.items():
            if (
                mapped in CHARS
                and orig in (found_text or "")
                and f"\\{mapped}" in proc_str
            ):
                proc_str = proc_str.replace(f"\\{mapped}", mapped)

        return proc_str

    tag2meth = {
        "acc": do_acc,
        "r": do_r,
        "bar": do_bar,
        "sSub": do_ssub,
        "sSup": do_ssup,
        "sSubSup": do_ssubsup,
        "sub": do_sub,
        "sup": do_sup,
        "f": do_f,
        "func": do_func,
        "fName": do_fname,
        "groupChr": do_groupchr,
        "d": do_d,
        "rad": do_rad,
        "eqArr": do_eqarr,
        "limLow": do_limlow,
        "limUpp": do_limupp,
        "lim": do_lim,
        "m": do_m,
        "mr": do_mr,
        "nary": do_nary,
    }


def omml_element_to_latex(element: _Element) -> str:
    """Convert an ``m:oMath`` or ``m:oMathPara`` element into a LaTeX string."""
    tag = element.tag if isinstance(element.tag, str) else ""
    if tag == f"{OMML_NS}oMathPara":
        parts = [
            str(oMath2Latex(child)).strip()
            for child in element.findall(f"{OMML_NS}oMath")
        ]
        parts = [p for p in parts if p]
        return r" \\ ".join(parts)
    return str(oMath2Latex(element)).strip()


def format_omml_markdown(element: _Element, *, display: bool = False) -> str:
    """Render an OMML element as inline ``$...$`` or display ``$$...$$`` LaTeX."""
    latex = omml_element_to_latex(element)
    if not latex:
        return ""
    if display:
        return f"$$\n{latex}\n$$"
    return f"${latex}$"


def convert_omml_xml(xml_string: str) -> list[str]:
    """Extract and convert every ``m:oMath`` element in an XML snippet to LaTeX."""
    root = ET.fromstring(xml_string.encode("utf-8") if isinstance(xml_string, str) else xml_string)
    if root.tag == f"{OMML_NS}oMath":
        val = str(oMath2Latex(root)).strip()
        return [val] if val else []
    out = []
    for omath in root.findall(f".//{OMML_NS}oMath"):
        val = str(oMath2Latex(omath)).strip()
        if val:
            out.append(val)
    return out
