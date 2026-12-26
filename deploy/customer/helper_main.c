// SPDX-License-Identifier: CPAL-1.0
// The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
// “License”); you may not use this file except in compliance with the License. You may obtain a copy
// of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
// Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
// computer network and provide for limited attribution for the Original Developer. In addition,
// Exhibit A has been modified to be consistent with Exhibit B.
// Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
// KIND, either express or implied. See the License for the specific language governing rights and
// limitations under the License.
// The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
// The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
// Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

// Use the existing Python CLI contract but accept only built-in entry points.
#include <Python.h>
#include <string.h>
#define MODULE(n) PyMODINIT_FUNC PyInit_##n(void);
MODULE(convert_model)
MODULE(network_manager)
MODULE(ota_updater)
MODULE(edid_cloner)
MODULE(feedback_sanitizer)
MODULE(rknn_model_check)
#undef MODULE
#define ENTRY(n) {#n, PyInit_##n}
static struct _inittab helpers[] = {
    ENTRY(convert_model), ENTRY(network_manager), ENTRY(ota_updater),
    ENTRY(edid_cloner), ENTRY(feedback_sanitizer), ENTRY(rknn_model_check),
    {NULL, NULL}
};
int main(int argc, char **argv) {
    if (argc < 2) return 2;
    const char *file = strrchr(argv[1], '/');
    file = file ? file + 1 : argv[1];
    const char *name = NULL;
    for (int i = 0; helpers[i].name; i++) {
        const char *item = helpers[i].name;
        size_t n = strlen(item);
        if (!strncmp(file, item, n) && (!file[n] || !strcmp(file+n, ".py")))
            name = item;
    }
    if (!name || PyImport_ExtendInittab(helpers) < 0) return 2;
    PyPreConfig pre;
    PyPreConfig_InitIsolatedConfig(&pre);
    pre.utf8_mode = 1;
    if (PyStatus_Exception(Py_PreInitialize(&pre))) return 1;
    PyConfig cfg;
    PyConfig_InitIsolatedConfig(&cfg);
    cfg.parse_argv = 0;
    cfg.write_bytecode = 0;
    cfg.buffered_stdio = 0;
    if (PyStatus_Exception(PyConfig_SetString(&cfg, &cfg.program_name, L"/usr/bin/python3")) ||
        PyStatus_Exception(PyConfig_SetBytesArgv(&cfg, argc-1, argv+1)) ||
        PyStatus_Exception(Py_InitializeFromConfig(&cfg))) {
        PyConfig_Clear(&cfg);
        return 1;
    }
    PyConfig_Clear(&cfg);
    PyObject *mod = PyImport_ImportModule(name);
    PyObject *result = mod ? PyObject_CallMethod(mod, "main", NULL) : NULL;
    long code = !result ? 1 : result == Py_None ? 0 : PyLong_AsLong(result);
    if (PyErr_Occurred()) PyErr_Print();
    Py_XDECREF(result);
    Py_XDECREF(mod);
    return Py_FinalizeEx() < 0 ? 1 : (int)code;
}
