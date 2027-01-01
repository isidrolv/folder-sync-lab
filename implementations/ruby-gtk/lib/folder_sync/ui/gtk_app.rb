# frozen_string_literal: true

# ESTADO: BLOQUEADO / NO EJECUTADO.
# El gem gtk3 y el runtime GTK3 no están instalados en el entorno verificado.
# Este archivo solo declara el punto de entrada previsto y falla de forma
# explícita. No es una interfaz funcional y no se incluye como prueba pasada.

require_relative "../errors"

module FolderSync
  module UI
    class GtkUnavailable < Unsupported; end

    class GtkApp
      def self.available?
        Gem::Specification.find_all_by_name("gtk3").any?
      rescue StandardError
        false
      end

      def self.run(*_args)
        raise GtkUnavailable,
              "GTK3 UI blocked: gtk3 gem / GTK3 runtime are not available in this environment"
      end
    end
  end
end
