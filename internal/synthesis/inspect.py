"""Read Python source from stdin. Do not import modules from the checkout."""
import ast
import json
import sys

out = {k: [] for k in ("packages", "imports", "entry", "operations", "blockers")}


def text(expr):
    return ast.unparse(expr)[:250] if expr is not None else ""


def add_function(file, fn, imports):
    params = fn.args.posonlyargs + fn.args.args
    defaults = [None] * (len(params) - len(fn.args.defaults)) + fn.args.defaults
    inputs = []
    for arg, default in zip(params + fn.args.kwonlyargs, defaults + fn.args.kw_defaults):
        inputs.append(dict(name=arg.arg, type=text(arg.annotation), required=default is None,
                           default=text(default), line=arg.lineno,
                           kind="keyword" if arg in fn.args.kwonlyargs else "argument"))
    op = dict(source=file, line=fn.lineno, end=fn.end_lineno, surface="library", language="python",
              name=fn.name, signature=fn.name + "(" + ast.unparse(fn.args) + ")",
              inputs=inputs, returns=text(fn.returns), dependencies=sorted(imports))
    if fn.args.vararg or fn.args.kwarg or isinstance(fn, ast.AsyncFunctionDef) or fn.decorator_list:
        op["uncertain"] = "requires a variadic, asynchronous or decorated call adapter"
    if fn.returns:
        op["signature"] += " -> " + op["returns"]
    for deco in fn.decorator_list:
        if not isinstance(deco, ast.Call) or not deco.args or not isinstance(deco.args[0], ast.Constant):
            continue
        if isinstance(deco.func, ast.Attribute) and deco.func.attr in ("route", "get", "post", "put", "delete", "patch"):
            op.update(surface="http", name=deco.func.attr.upper() + " " + str(deco.args[0].value),
                      action=fn.name, effects=["http"])
    effects = set(op.get("effects", []))
    for call in ast.walk(fn):
        if not isinstance(call, ast.Call):
            continue
        name = text(call.func).split(".", 1)[0]
        effect = {"open": "filesystem", "pathlib": "filesystem", "print": "stdout",
                  "requests": "network", "socket": "network", "random": "random",
                  "time": "clock", "subprocess": "process", "input": "stdin"}.get(name)
        if effect:
            effects.add(effect)
    op["effects"] = sorted(effects)
    out["operations"].append(op)


for file, body in json.load(sys.stdin).items():
    try:
        tree = ast.parse(body, filename=file)
    except (SyntaxError, ValueError, RecursionError) as error:
        out["blockers"].append(f"{file}: {error}")
        continue
    out["packages"].append(file.removesuffix(".py").replace("/", ".").removesuffix(".__init__"))
    imports = set()
    exported = None
    for node in tree.body:
        if isinstance(node, ast.Import):
            imports.update(s.name for s in node.names)
        if isinstance(node, ast.ImportFrom):
            imports.add("." * node.level + (node.module or ""))
        if isinstance(node, ast.If) and text(node.test) in ("__name__ == '__main__'", "'__main__' == __name__"):
            out["entry"].append(dict(source=file, line=node.lineno))
            app = dict(source=file, line=node.lineno, end=node.end_lineno,
                       surface="application", language="python", action="__main__")
            if not any(isinstance(expr, ast.Attribute) and text(expr) in
                       ("sys.argv", "argparse.ArgumentParser", "click.command", "typer.Typer")
                       for expr in ast.walk(tree)):
                app["uncertain"] = "confirm this program accepts noninteractive CLI probes"
            out["operations"].append(app)
        if isinstance(node, ast.Assign) and any(text(t) == "__all__" for t in node.targets):
            if isinstance(node.value, (ast.Tuple, ast.List)) and all(
                    isinstance(t, ast.Constant) and isinstance(t.value, str) for t in node.value.elts):
                exported = {s.value for s in node.value.elts}
    out["imports"].extend(sorted(imports))
    for node in tree.body:
        if not isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            continue
        public = node.name in exported if exported is not None else not node.name.startswith("_")
        if not public:
            continue
        add_function(file, node, imports)

json.dump(out, sys.stdout)
